package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	_ "github.com/gogpu/gg/gpu" // enable GPU SDF acceleration

	"github.com/gogpu/gogpu"
	"github.com/gogpu/systray"
	"github.com/gogpu/ui/app"
	"github.com/gogpu/ui/core/button"
	"github.com/gogpu/ui/core/checkbox"
	"github.com/gogpu/ui/core/dialog"
	"github.com/gogpu/ui/core/listview"
	"github.com/gogpu/ui/core/textfield"
	"github.com/gogpu/ui/desktop"
	"github.com/gogpu/ui/primitives"
	"github.com/gogpu/ui/state"
	"github.com/gogpu/ui/theme/fluent"
	"github.com/gogpu/ui/widget"
	"github.com/shirou/gopsutil/v3/disk"
)

//go:embed lang/no.json
var embeddedNoLang []byte

// GuiMessage acts as our cross-goroutine payload.
type GuiMessage struct {
	Type string
	Data any
}

// Global dictionary for translations.
var langData map[string]string

type MediaCopierApp struct {
	gogpuApp    *gogpu.App
	uiApp       *app.App
	tray        *systray.SystemTray
	fluentTheme *fluent.Theme

	mu              sync.RWMutex
	sourceDrive     string
	destinationPath string
	copying         bool
	knownDrives     map[string]bool
	files           []string
	logs            []string

	guiQueue chan GuiMessage

	// Reactive UI signals
	statusSig      state.Signal[string]
	destSig        state.Signal[string]
	dateFolderSig  state.Signal[bool]
	deleteAfterSig state.Signal[bool]
	copyDisabled   state.Signal[bool]
	browseDisabled state.Signal[bool]
	fileCountSig   state.Signal[int]
	logCountSig    state.Signal[int]

	// List widgets for invalidation / auto-scroll
	fileListView *listview.Widget
	logListView  *listview.Widget
}

func main() {
	// Load Language File (disk override, falling back to embedded lang/no.json).
	loadLanguage()

	ft := fluent.NewTheme()

	gogpuApp := gogpu.NewApp(gogpu.DefaultConfig().
		WithTitle(getText("app_title", "USB Monitor & Copier")).
		WithSize(800, 600))
	gogpuApp.SetQuitOnLastWindowClosed(false)

	uiApp := app.New(
		app.WithWindowProvider(gogpuApp),
		app.WithPlatformProvider(gogpuApp),
		app.WithEventSource(gogpuApp.EventSource()),
		app.WithTheme(ft.AsTheme()),
	)

	appInstance := &MediaCopierApp{
		gogpuApp:       gogpuApp,
		uiApp:          uiApp,
		fluentTheme:    ft,
		knownDrives:    getRemovableDrives(),
		guiQueue:       make(chan GuiMessage, 100),
		statusSig:      state.NewSignal(getText("waiting_for_drive", "Waiting for a new USB drive to be connected...")),
		destSig:        state.NewSignal(""),
		dateFolderSig:  state.NewSignal(true),
		deleteAfterSig: state.NewSignal(false),
		copyDisabled:   state.NewSignal(true),
		browseDisabled: state.NewSignal(false),
		fileCountSig:   state.NewSignal(0),
		logCountSig:    state.NewSignal(0),
	}

	uiApp.SetRoot(appInstance.buildUI(ft))
	appInstance.loadPreferences()

	// --- SYSTEM TRAY INTEGRATION (Pure Go, Zero CGO) ---
	appInstance.setupSystemTray()

	// Intercept window close button to hide to system tray instead of exiting.
	var closeHookOnce sync.Once
	gogpuApp.OnSurfaceAvailable(func() {
		closeHookOnce.Do(func() {
			if win := gogpuApp.PrimaryWindow(); win != nil {
				win.SetOnClose(func() bool {
					win.Hide()
					return false
				})
			}
		})
	})
	// ---------------------------------------------------

	// Start background goroutines.
	go appInstance.processQueue()
	go appInstance.monitorUsbDrives()

	appInstance.logMessage(getText("monitoring_started", "Monitoring started. Initial drives: %d", len(appInstance.knownDrives)))

	if err := desktop.Run(gogpuApp, uiApp); err != nil {
		log.Fatal(err)
	}
	if appInstance.tray != nil {
		appInstance.tray.Remove()
	}
}

func (a *MediaCopierApp) setupSystemTray() {
	tray := systray.New()
	a.tray = tray

	showWindow := func() {
		if win := a.gogpuApp.PrimaryWindow(); win != nil {
			win.Show()
			a.gogpuApp.RequestRedraw()
		}
	}

	menu := systray.NewMenu()
	menu.Add("Show Window", showWindow)
	menu.AddSeparator()
	menu.Add("Quit Application", func() {
		tray.Remove()
		a.gogpuApp.Quit()
	})

	tray.SetIcon(generateTrayIconPNG()).
		SetTemplateIcon(generateTemplateIconPNG()).
		SetTooltip(getText("app_title", "USB Monitor & Copier")).
		SetMenu(menu)
	tray.OnClick(showWindow)
	tray.Show()
}

// loadLanguage reads lang/no.json from disk if present, otherwise uses the embedded copy.
func loadLanguage() {
	langData = make(map[string]string)

	filePath := filepath.Join("lang", "no.json")
	data, err := os.ReadFile(filePath)
	if err != nil {
		data = embeddedNoLang
	}
	if len(data) == 0 {
		fmt.Println("Warning: lang/no.json not found. Falling back to English.")
		return
	}

	if err := json.Unmarshal(data, &langData); err != nil {
		fmt.Println("Error parsing lang/no.json:", err)
	}
}

// getText retrieves a string from the translation map or uses a fallback, supporting formatting.
func getText(key string, fallback string, args ...any) string {
	val, exists := langData[key]
	if !exists {
		val = fallback
	}
	if len(args) > 0 {
		return fmt.Sprintf(val, args...)
	}
	return val
}

func (a *MediaCopierApp) buildUI(ft *fluent.Theme) widget.Widget {
	cs := ft.Colors
	headingColor := cs.OnSurface
	bodyColor := cs.OnSurface
	secondaryTextColor := cs.OnSurfaceSecond
	borderColor := cs.StrokeDefault
	surfaceBg := cs.SurfaceSecondary
	cardBg := cs.Surface

	listPainter := fluentListViewPainter{theme: ft}
	btnPainter := fluent.ButtonPainter{Theme: ft}
	checkPainter := fluent.CheckboxPainter{Theme: ft}
	textFieldPainter := fluent.TextFieldPainter{Theme: ft}

	// 1. Status Area
	statusArea := primitives.VBox(
		primitives.Text(getText("status_frame", "Status")).
			FontSize(14).Bold().Color(headingColor),
		primitives.Text("").
			ContentSignal(a.statusSig.AsReadonly()).
			FontSize(13).Color(secondaryTextColor),
	).Gap(4).Padding(12).Background(cardBg).Rounded(8).BorderStyle(1, borderColor)

	// 2. Files Area
	a.fileListView = listview.New(
		listview.ItemCountSignal(a.fileCountSig),
		listview.FixedItemHeight(24),
		listview.PainterOpt(listPainter),
		listview.BuildItem(func(ctx listview.ItemContext) widget.Widget {
			a.mu.RLock()
			var label string
			if ctx.Index >= 0 && ctx.Index < len(a.files) {
				label = a.files[ctx.Index]
			}
			a.mu.RUnlock()
			return primitives.Box(
				primitives.Text(label).FontSize(13).Color(bodyColor),
			).PaddingXY(10, 4)
		}),
		listview.Divider(true),
	)

	filesArea := primitives.VBox(
		primitives.Text(getText("files_frame", "Files on USB Drive")).
			FontSize(14).Bold().Color(headingColor),
		primitives.Expanded(
			primitives.Box(a.fileListView).
				Background(cardBg).
				Rounded(4).
				BorderStyle(1, borderColor),
		),
	).Gap(6)

	// 3. Destination & Actions Area
	destField := textfield.New(
		textfield.ValueSignal(a.destSig),
		textfield.Placeholder(getText("copy_to_label", "Copy to Folder:")),
		textfield.PainterOpt(textFieldPainter),
		textfield.OnChange(func(val string) {
			a.mu.Lock()
			a.destinationPath = val
			a.mu.Unlock()
			a.syncCopyButtonState()
		}),
	)

	browseBtn := button.New(
		button.TextOpt(getText("browse_button", "Browse...")),
		button.VariantOpt(button.Outlined),
		button.PainterOpt(btnPainter),
		button.DisabledSignal(a.browseDisabled),
		button.OnClick(a.selectDestination),
	)

	destRow := primitives.HBox(
		primitives.Text(getText("copy_to_label", "Copy to Folder:")).
			FontSize(13).Color(headingColor),
		primitives.Expanded(destField),
		browseBtn,
	).Gap(8).CrossAlign(primitives.CrossAxisCenter)

	dateCheck := checkbox.New(
		checkbox.LabelOpt(getText("date_folder_check", "Create Date-Stamped Folder (DD-MM-YYYY)")),
		checkbox.CheckedSignal(a.dateFolderSig),
		checkbox.PainterOpt(checkPainter),
	)

	deleteCheck := checkbox.New(
		checkbox.LabelOpt(getText("delete_source_check", "Delete Originals From USB After Verification")),
		checkbox.CheckedSignal(a.deleteAfterSig),
		checkbox.PainterOpt(checkPainter),
	)

	optionsRow := primitives.HBox(dateCheck, deleteCheck).
		Gap(16).
		CrossAlign(primitives.CrossAxisCenter)

	copyBtn := button.New(
		button.TextOpt(getText("copy_button", "Copy Files & Verify")),
		button.VariantOpt(button.Filled),
		button.PainterOpt(btnPainter),
		button.DisabledSignal(a.copyDisabled),
		button.OnClick(a.startCopyProcess),
	)

	destArea := primitives.VBox(
		primitives.Text(getText("destination_frame", "Destination & Actions")).
			FontSize(14).Bold().Color(headingColor),
		destRow,
		optionsRow,
		copyBtn,
	).Gap(10).Padding(12).Background(cardBg).Rounded(8).BorderStyle(1, borderColor)

	// 4. Log Area
	a.logListView = listview.New(
		listview.ItemCountSignal(a.logCountSig),
		listview.FixedItemHeight(22),
		listview.PainterOpt(listPainter),
		listview.BuildItem(func(ctx listview.ItemContext) widget.Widget {
			a.mu.RLock()
			var line string
			if ctx.Index >= 0 && ctx.Index < len(a.logs) {
				line = a.logs[ctx.Index]
			}
			a.mu.RUnlock()
			return primitives.Box(
				primitives.Text(line).FontSize(12).Color(secondaryTextColor),
			).PaddingXY(10, 3)
		}),
	)

	logArea := primitives.VBox(
		primitives.Text(getText("log_frame", "Log")).
			FontSize(14).Bold().Color(headingColor),
		primitives.Expanded(
			primitives.Box(a.logListView).
				Background(cardBg).
				Rounded(4).
				BorderStyle(1, borderColor),
		),
	).Gap(6)

	return primitives.VBox(
		statusArea,
		primitives.Expanded(filesArea),
		destArea,
		primitives.Expanded(logArea),
	).Padding(16).Gap(12).Background(surfaceBg)
}

func (a *MediaCopierApp) syncCopyButtonState() {
	a.mu.RLock()
	canCopy := a.sourceDrive != "" && a.destinationPath != "" && !a.copying
	a.mu.RUnlock()
	a.copyDisabled.Set(!canCopy)
	a.gogpuApp.RequestRedraw()
}

func getRemovableDrives() map[string]bool {
	drives := make(map[string]bool)
	partitions, err := disk.Partitions(false)
	if err != nil {
		return drives
	}

	for _, p := range partitions {
		optsString := strings.Join(p.Opts, ",")
		if strings.Contains(optsString, "removable") || strings.Contains(optsString, "external") {
			drives[p.Mountpoint] = true
			continue
		}
		if strings.HasPrefix(p.Mountpoint, "/media") || strings.HasPrefix(p.Mountpoint, "/run/media") {
			drives[p.Mountpoint] = true
		}
	}
	return drives
}

func (a *MediaCopierApp) monitorUsbDrives() {
	for {
		time.Sleep(2 * time.Second)
		currentDrives := getRemovableDrives()

		for drive := range currentDrives {
			if !a.knownDrives[drive] {
				a.guiQueue <- GuiMessage{Type: "NEW_DRIVE", Data: drive}
				break
			}
		}

		for drive := range a.knownDrives {
			if !currentDrives[drive] {
				a.guiQueue <- GuiMessage{Type: "REMOVED_DRIVE", Data: drive}
			}
		}

		a.knownDrives = currentDrives
	}
}

func (a *MediaCopierApp) processQueue() {
	for msg := range a.guiQueue {
		switch msg.Type {
		case "LOG":
			text := msg.Data.(string)
			a.mu.Lock()
			a.logs = append(a.logs, text)
			count := len(a.logs)
			a.mu.Unlock()

			a.logCountSig.Set(count)
			if a.logListView != nil {
				a.logListView.InvalidateData()
				a.logListView.ScrollToIndex(count - 1)
			}
			a.gogpuApp.RequestRedraw()

		case "NEW_DRIVE":
			drive := msg.Data.(string)
			a.resetUIForNewDrive()
			a.mu.Lock()
			a.sourceDrive = drive
			a.mu.Unlock()

			statusMsg := getText("new_drive_detected", "New USB drive detected: %s", drive)
			a.statusSig.Set(statusMsg)
			a.logMessage(getText("listing_files", "Detected drive: %s. Listing files...", drive))
			if a.tray != nil {
				a.tray.ShowNotification(getText("app_title", "USB Monitor & Copier"), statusMsg)
			}

			a.syncCopyButtonState()
			go a.listFilesOnDrive(drive)

		case "REMOVED_DRIVE":
			drive := msg.Data.(string)
			a.logMessage(getText("drive_removed", "Drive removed: %s", drive))
			a.mu.RLock()
			isActive := drive == a.sourceDrive
			a.mu.RUnlock()
			if isActive {
				a.logMessage(getText("active_drive_disconnected", "Active USB drive has been disconnected."))
				a.resetUIForNewDrive()
			}

		case "FILE_LIST":
			files := msg.Data.([]string)
			a.mu.Lock()
			a.files = files
			count := len(files)
			a.mu.Unlock()

			a.fileCountSig.Set(count)
			if a.fileListView != nil {
				a.fileListView.InvalidateData()
			}
			a.gogpuApp.RequestRedraw()

		case "COPY_COMPLETE":
			results := msg.Data.([]int)
			a.mu.Lock()
			a.copying = false
			a.mu.Unlock()
			a.browseDisabled.Set(false)
			a.syncCopyButtonState()

			summary := getText("process_complete", "Process Complete. Copied: %d, Verified: %d, Failed: %d.", results[0], results[1], results[2])
			a.logMessage(strings.Repeat("-", 20))
			a.logMessage(summary)
			finalStatus := summary + getText("safe_to_eject", " You can now safely eject the USB.")
			a.statusSig.Set(finalStatus)
			if a.tray != nil {
				a.tray.ShowNotification(getText("app_title", "USB Monitor & Copier"), finalStatus)
			}
			a.gogpuApp.RequestRedraw()
		}
	}
}

func (a *MediaCopierApp) listFilesOnDrive(drivePath string) {
	var filePaths []string

	err := filepath.WalkDir(drivePath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(drivePath, path)
			filePaths = append(filePaths, rel)
		}
		return nil
	})

	if err != nil {
		a.logMessage(getText("error_listing_files", "Error listing files: %v", err))
		return
	}

	if len(filePaths) == 0 {
		a.logMessage(getText("no_files_found", "No files found on the drive."))
		return
	}

	sort.Strings(filePaths)
	a.guiQueue <- GuiMessage{Type: "FILE_LIST", Data: filePaths}
	a.logMessage(getText("found_files", "Found %d files.", len(filePaths)))
}

func (a *MediaCopierApp) selectDestination() {
	a.mu.RLock()
	initialDir := a.destinationPath
	a.mu.RUnlock()

	go func() {
		paths, err := a.gogpuApp.ShowOpenFileDialog(gogpu.FileDialogOptions{
			Title:            getText("copy_to_label", "Copy to Folder:"),
			Directory:        true,
			InitialDirectory: initialDir,
		})
		if err != nil || len(paths) == 0 {
			return
		}

		path := paths[0]
		a.mu.Lock()
		a.destinationPath = path
		a.mu.Unlock()

		a.destSig.Set(path)
		a.syncCopyButtonState()
		a.logMessage(getText("destination_set", "Destination set to: %s", path))
		_ = saveConfig(appConfig{LastDestination: path})
	}()
}

func (a *MediaCopierApp) startCopyProcess() {
	a.mu.RLock()
	src := a.sourceDrive
	dst := a.destinationPath
	a.mu.RUnlock()

	if src == "" || dst == "" {
		a.logMessage(getText("error_no_source_dest", "Error: Source drive or destination not set."))
		return
	}

	if a.deleteAfterSig.Get() {
		confirmed := false
		dlg := dialog.New(
			dialog.Title(getText("confirm_delete_title", "Confirm Permanent Deletion")),
			dialog.Content(
				primitives.Text(getText("confirm_delete_message", "WARNING: You have selected to delete original files. Continue?")).
					FontSize(14).
					Color(a.fluentTheme.Colors.OnSurfaceSecond),
			),
			dialog.PainterOpt(fluent.DialogPainter{Theme: a.fluentTheme}),
			dialog.Actions(
				dialog.Action{
					Label:   "Cancel",
					Variant: dialog.VariantTextOnly,
				},
				dialog.Action{
					Label: "Continue",
					OnClick: func() {
						confirmed = true
						a.executeCopy()
					},
					Variant: dialog.VariantFilled,
					Default: true,
				},
			),
			dialog.OnClose(func() {
				if !confirmed {
					a.logMessage(getText("copy_cancelled_by_user", "Copy process cancelled by user."))
				}
			}),
		)
		dlg.Show(a.uiApp.Window().Context())
		a.gogpuApp.RequestRedraw()
		return
	}

	a.executeCopy()
}

func (a *MediaCopierApp) executeCopy() {
	a.mu.RLock()
	source := a.sourceDrive
	finalDest := a.destinationPath
	a.mu.RUnlock()

	if a.dateFolderSig.Get() {
		finalDest = filepath.Join(finalDest, time.Now().Format("02-01-2006"))
		a.logMessage(getText("date_folder_enabled", "Date-stamped folder enabled: %s", finalDest))
	}

	if err := os.MkdirAll(finalDest, os.ModePerm); err != nil {
		a.logMessage(getText("error_creating_folder", "ERROR: Could not create destination folder: %v", err))
		return
	}

	a.mu.Lock()
	a.copying = true
	a.mu.Unlock()
	a.copyDisabled.Set(true)
	a.browseDisabled.Set(true)
	a.gogpuApp.RequestRedraw()

	a.logMessage(getText("starting_copy", "Starting file copy and verification process..."))

	deleteOriginals := a.deleteAfterSig.Get()
	go a.copyAndVerify(source, finalDest, deleteOriginals)
}

func (a *MediaCopierApp) copyAndVerify(source, dest string, deleteAfterCopy bool) {
	copied, verified, failed := 0, 0, 0

	defer func() {
		a.guiQueue <- GuiMessage{Type: "COPY_COMPLETE", Data: []int{copied, verified, failed}}
	}()

	_ = filepath.WalkDir(source, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if _, statErr := os.Stat(source); os.IsNotExist(statErr) {
			a.logMessage(getText("copy_aborted_disconnect", "ERROR: Source drive was disconnected. Aborting copy."))
			return fmt.Errorf("disconnected")
		}

		relPath, _ := filepath.Rel(source, path)
		destPath := filepath.Join(dest, relPath)

		if d.IsDir() {
			_ = os.MkdirAll(destPath, os.ModePerm)
			return nil
		}

		// 1. Copy
		if err := copyFile(path, destPath); err != nil {
			a.logMessage(getText("error_copying_file", "ERROR copying %s: %v", relPath, err))
			failed++
			return nil
		}
		copied++

		// 2. Verify
		srcHash, _ := calculateSHA256(path)
		destHash, _ := calculateSHA256(destPath)

		if srcHash != "" && srcHash == destHash {
			a.logMessage(getText("file_ok", "%s: Copied and verified OK.", relPath))
			verified++

			// 3. Delete Logic
			if deleteAfterCopy {
				a.logMessage(getText("deleting_source_file", "  └─ Deleting from source: %s", relPath))
				_ = os.Remove(path)
			}
		} else {
			a.logMessage(getText("verification_failed", "%s: FAILED verification!", relPath))
			failed++
		}
		return nil
	})
}

// Helpers
func copyFile(src, dst string) error {
	source, err := os.Open(src)
	if err != nil {
		return err
	}
	defer source.Close()

	destination, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer destination.Close()

	_, err = io.Copy(destination, source)
	return err
}

func calculateSHA256(filePath string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (a *MediaCopierApp) logMessage(message string) {
	a.guiQueue <- GuiMessage{Type: "LOG", Data: message}
}

func (a *MediaCopierApp) resetUIForNewDrive() {
	a.mu.Lock()
	a.sourceDrive = ""
	a.files = nil
	a.logs = nil
	a.mu.Unlock()

	a.statusSig.Set(getText("waiting_for_drive", "Waiting for a new USB drive to be connected..."))
	a.fileCountSig.Set(0)
	a.logCountSig.Set(0)
	if a.fileListView != nil {
		a.fileListView.InvalidateData()
	}
	if a.logListView != nil {
		a.logListView.InvalidateData()
	}
	a.syncCopyButtonState()
}

func (a *MediaCopierApp) loadPreferences() {
	cfg := loadConfig()
	if cfg.LastDestination != "" {
		if stat, err := os.Stat(cfg.LastDestination); err == nil && stat.IsDir() {
			a.mu.Lock()
			a.destinationPath = cfg.LastDestination
			a.mu.Unlock()
			a.destSig.Set(cfg.LastDestination)
			a.logMessage(getText("loaded_destination", "Loaded last destination: %s", cfg.LastDestination))
		}
	}
}
