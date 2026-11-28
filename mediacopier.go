package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/shirou/gopsutil/v3/disk"
)

// GuiMessage acts as our cross-thread payload
type GuiMessage struct {
	Type string
	Data any
}

// Global dictionary for translations
var langData map[string]string

type UsbCopyApp struct {
	fyneApp fyne.App
	window  fyne.Window

	sourceDrive     string
	destinationPath string
	useDateFolder   bool
	deleteAfterCopy bool
	knownDrives     map[string]bool

	guiQueue chan GuiMessage

	// UI Widgets
	statusLabel *widget.Label
	fileList    *widget.Entry
	destEntry   *widget.Entry
	browseBtn   *widget.Button
	copyBtn     *widget.Button
	dateCheck   *widget.Check
	deleteCheck *widget.Check
	logArea     *widget.Entry
}

func main() {
	// Load Language File
	loadLanguage()

	// NewWithID allows us to use built-in preferences
	fyneApp := app.NewWithID("com.usbcopy.app")
	win := fyneApp.NewWindow(getText("app_title", "USB Monitor & Copier"))
	win.Resize(fyne.NewSize(800, 600))

	appInstance := &UsbCopyApp{
		fyneApp:       fyneApp,
		window:        win,
		knownDrives:   getRemovableDrives(),
		guiQueue:      make(chan GuiMessage, 100),
		useDateFolder: true, // Set default
	}

	appInstance.buildUI()
	appInstance.loadPreferences()

	// --- SYSTEM TRAY INTEGRATION ---
	fyneApp.SetIcon(theme.StorageIcon())

	if desk, ok := fyneApp.(desktop.App); ok {
		m := fyne.NewMenu("USB Copier",
			fyne.NewMenuItem("Show Window", func() {
				win.Show()
			}),
			fyne.NewMenuItemSeparator(),
			fyne.NewMenuItem("Quit Application", func() {
				fyneApp.Quit()
			}))
		desk.SetSystemTrayMenu(m)
	}

	win.SetCloseIntercept(func() {
		win.Hide()
	})
	// -------------------------------

	// Start Goroutines
	go appInstance.processQueue()
	go appInstance.monitorUsbDrives()

	appInstance.logMessage(getText("monitoring_started", "Monitoring started. Initial drives: %d", len(appInstance.knownDrives)))

	win.ShowAndRun()
}

// loadLanguage reads the JSON file into the langData map
func loadLanguage() {
	langData = make(map[string]string)

	filePath := filepath.Join("lang", "no.json")
	file, err := os.Open(filePath)
	if err != nil {
		fmt.Println("Warning: lang/no.json not found. Falling back to English.")
		return
	}
	defer file.Close()

	bytes, err := io.ReadAll(file)
	if err != nil {
		fmt.Println("Error reading lang/no.json:", err)
		return
	}

	err = json.Unmarshal(bytes, &langData)
	if err != nil {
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

func (a *UsbCopyApp) buildUI() {
	a.statusLabel = widget.NewLabel(getText("waiting_for_drive", "Waiting for a new USB drive to be connected..."))

	a.fileList = widget.NewMultiLineEntry()
	a.fileList.Disable()
	fileScroll := container.NewScroll(a.fileList)

	a.destEntry = widget.NewEntry()

	a.browseBtn = widget.NewButton(getText("browse_button", "Browse..."), a.selectDestination)

	a.dateCheck = widget.NewCheck(getText("date_folder_check", "Create Date-Stamped Folder (DD-MM-YYYY)"), func(checked bool) {
		a.useDateFolder = checked
	})
	a.dateCheck.SetChecked(true)

	a.deleteCheck = widget.NewCheck(getText("delete_source_check", "Delete Originals From USB After Verification"), func(checked bool) {
		a.deleteAfterCopy = checked
	})

	a.copyBtn = widget.NewButton(getText("copy_button", "Copy Files & Verify"), a.startCopyProcess)
	a.copyBtn.Importance = widget.HighImportance
	a.copyBtn.Disable()

	a.logArea = widget.NewMultiLineEntry()
	a.logArea.Disable()
	logScroll := container.NewScroll(a.logArea)

	// --- Layout Arrangement ---

	destLayout := container.NewBorder(nil, nil, widget.NewLabel(getText("copy_to_label", "Copy to Folder:")), a.browseBtn, a.destEntry)
	optionsLayout := container.NewHBox(a.dateCheck, a.deleteCheck)

	// 1. Status Area
	statusArea := container.NewVBox(
		widget.NewLabelWithStyle(getText("status_frame", "Status"), fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		a.statusLabel,
		widget.NewSeparator(),
	)

	// 2. Files Area
	filesArea := container.NewBorder(
		widget.NewLabelWithStyle(getText("files_frame", "Files on USB Drive"), fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		nil, nil, nil, fileScroll,
	)

	// 3. Destination Area
	destArea := container.NewVBox(
		widget.NewSeparator(),
		widget.NewLabelWithStyle(getText("destination_frame", "Destination & Actions"), fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		destLayout,
		optionsLayout,
		a.copyBtn,
		widget.NewSeparator(),
	)

	// 4. Log Area
	logArea := container.NewBorder(
		widget.NewLabelWithStyle(getText("log_frame", "Log"), fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		nil, nil, nil, logScroll,
	)

	bottomSection := container.NewBorder(destArea, nil, nil, nil, logArea)
	mainSplit := container.NewVSplit(filesArea, bottomSection)
	mainSplit.SetOffset(0.4) 

	content := container.NewBorder(statusArea, nil, nil, nil, mainSplit)
	a.window.SetContent(container.NewPadded(content))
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

func (a *UsbCopyApp) monitorUsbDrives() {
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

func (a *UsbCopyApp) processQueue() {
	for msg := range a.guiQueue {
		switch msg.Type {
		case "LOG":
			text := msg.Data.(string)
			a.logArea.SetText(a.logArea.Text + text + "\n")
		case "NEW_DRIVE":
			drive := msg.Data.(string)
			a.resetUIForNewDrive()
			a.sourceDrive = drive
			a.statusLabel.SetText(getText("new_drive_detected", "New USB drive detected: %s", drive))
			a.logMessage(getText("listing_files", "Detected drive: %s. Listing files...", drive))

			if a.destinationPath != "" {
				a.copyBtn.Enable()
			}
			go a.listFilesOnDrive(drive)

		case "REMOVED_DRIVE":
			drive := msg.Data.(string)
			a.logMessage(getText("drive_removed", "Drive removed: %s", drive))
			if drive == a.sourceDrive {
				a.logMessage(getText("active_drive_disconnected", "Active USB drive has been disconnected."))
				a.resetUIForNewDrive()
			}

		case "FILE_LIST":
			a.fileList.SetText(msg.Data.(string))

		case "COPY_COMPLETE":
			results := msg.Data.([]int)
			summary := getText("process_complete", "Process Complete. Copied: %d, Verified: %d, Failed: %d.", results[0], results[1], results[2])
			a.logMessage(strings.Repeat("-", 20))
			a.logMessage(summary)
			a.statusLabel.SetText(summary + getText("safe_to_eject", " You can now safely eject the USB."))
		}
	}
}

func (a *UsbCopyApp) listFilesOnDrive(drivePath string) {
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
	a.guiQueue <- GuiMessage{Type: "FILE_LIST", Data: strings.Join(filePaths, "\n")}
	a.logMessage(getText("found_files", "Found %d files.", len(filePaths)))
}

func (a *UsbCopyApp) selectDestination() {
	dialog.ShowFolderOpen(func(uri fyne.ListableURI, err error) {
		if uri != nil {
			path := uri.Path()
			a.destinationPath = path
			a.destEntry.SetText(path)

			if a.sourceDrive != "" {
				a.copyBtn.Enable()
			}

			a.logMessage(getText("destination_set", "Destination set to: %s", path))
			a.fyneApp.Preferences().SetString("LastDestination", path)
		}
	}, a.window)
}

func (a *UsbCopyApp) startCopyProcess() {
	if a.sourceDrive == "" || a.destinationPath == "" {
		a.logMessage(getText("error_no_source_dest", "Error: Source drive or destination not set."))
		return
	}

	if a.deleteAfterCopy {
		dialog.ShowConfirm(
			getText("confirm_delete_title", "Confirm Permanent Deletion"),
			getText("confirm_delete_message", "WARNING: You have selected to delete original files. Continue?"),
			func(confirmed bool) {
				if confirmed {
					a.executeCopy()
				} else {
					a.logMessage(getText("copy_cancelled_by_user", "Copy process cancelled by user."))
				}
			}, a.window)
		return
	}

	a.executeCopy()
}

func (a *UsbCopyApp) executeCopy() {
	finalDest := a.destinationPath
	if a.useDateFolder {
		finalDest = filepath.Join(finalDest, time.Now().Format("02-01-2006"))
		a.logMessage(getText("date_folder_enabled", "Date-stamped folder enabled: %s", finalDest))
	}

	if err := os.MkdirAll(finalDest, os.ModePerm); err != nil {
		a.logMessage(getText("error_creating_folder", "ERROR: Could not create destination folder: %v", err))
		return
	}

	a.copyBtn.Disable()
	a.browseBtn.Disable()
	a.logMessage(getText("starting_copy", "Starting file copy and verification process..."))

	go a.copyAndVerify(a.sourceDrive, finalDest)
}

func (a *UsbCopyApp) copyAndVerify(source, dest string) {
	copied, verified, failed := 0, 0, 0

	defer func() {
		a.guiQueue <- GuiMessage{Type: "COPY_COMPLETE", Data: []int{copied, verified, failed}}
		a.browseBtn.Enable()
	}()

	filepath.WalkDir(source, func(path string, d fs.DirEntry, err error) error {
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
			os.MkdirAll(destPath, os.ModePerm)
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
			if a.deleteAfterCopy {
				a.logMessage(getText("deleting_source_file", "  └─ Deleting from source: %s", relPath))
				os.Remove(path)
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

func (a *UsbCopyApp) logMessage(message string) {
	a.guiQueue <- GuiMessage{Type: "LOG", Data: message}
}

func (a *UsbCopyApp) resetUIForNewDrive() {
	a.statusLabel.SetText(getText("waiting_for_drive", "Waiting for a new USB drive to be connected..."))
	a.fileList.SetText("")
	a.logArea.SetText("")
	a.copyBtn.Disable()
	a.sourceDrive = ""
}

func (a *UsbCopyApp) loadPreferences() {
	savedDest := a.fyneApp.Preferences().String("LastDestination")
	if savedDest != "" {
		if stat, err := os.Stat(savedDest); err == nil && stat.IsDir() {
			a.destinationPath = savedDest
			a.destEntry.SetText(savedDest)
			a.logMessage(getText("loaded_destination", "Loaded last destination: %s", savedDest))
		}
	}
}