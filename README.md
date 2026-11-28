# mediacopier

Copy contents of a USB/SD drive to a local folder with an optional date-stamped subfolder (`DD-MM-YYYY`), verify every file with SHA-256, and optionally delete originals from the USB/SD drive after verification.

Built in **100% Pure Go (`CGO_ENABLED=0`)** using [`gogpu/ui`](https://github.com/gogpu/ui), [`gogpu/gogpu`](https://github.com/gogpu/gogpu), and [`gogpu/systray`](https://github.com/gogpu/systray).

## Building

Requires **Go 1.25+**. No C compiler or CGO is needed.

### Linux / macOS

```bash
go mod tidy
CGO_ENABLED=0 go build -ldflags "-s -w" .
```

### Windows (PowerShell)

Use `-H=windowsgui` so launching `mediacopier.exe` does not open a console window:

```powershell
go mod tidy
$env:CGO_ENABLED="0"; go build -ldflags "-H=windowsgui -s -w" .
```

## Notes

- Translations are loaded from `lang/no.json` if present in the working directory, with an embedded copy as fallback.
- The last selected destination folder is saved to `mediacopier/config.json` inside your OS user config directory (`os.UserConfigDir()`).
- Closing the window minimizes it to the system tray; use the tray icon or menu to restore the window or quit.
