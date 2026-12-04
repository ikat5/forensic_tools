# Progress of the desktop app

Plan: [DESKTOP_APP_PROMPT.md](DESKTOP_APP_PROMPT.md). Decisions and WebKitGTK findings: [NOTES.md](NOTES.md), section 13 onwards.

| Phase | State |
|---|---|
| D1 Desktop shell | done |
| D2 Native integration | done |
| D3 Storage and Source interfaces | done |
| D4 Packaging | done, except `sudo apt install` and `sudo apt remove` on a real system (see below) |

## How it was tested

The app ran on two throwaway desktops, apart from the real one: a headless **mutter 50** (GNOME's Wayland compositor)
and **Xvfb with openbox** (X11). Mouse and keyboard input was injected there, and a test-only build read the state of the
page. GTK and WebKit came from the official Ubuntu 26.04 packages, unpacked without installing them.

## D1: desktop shell

`go vet` and `go test -race` are green, `make app` builds `bin/files-recovery`. MASTER_PROMPT section 14 inside the window:

| # | Check | Result |
|---|---|---|
| 1 | First start creates the disk; sidebar order | pass |
| 2 | `Holiday 2026` with Ctrl+Shift+N; all file types uploaded | pass (the files were handed to the page by the test; dragging them in from Nautilus is checked in D2) |
| 3 | Ctrl+A | pass |
| 4 | Copy and paste, `(copy)` names | pass |
| 5 | Cut and paste, conflict dialog | pass |
| 6 | Picture on the clipboard becomes `Pasted image ….png` | pass |
| 7 | Rename, Properties with inode and SHA-256, reload keeps the folder | pass |
| 8 | Context menu; Copy and Paste through it | menu content pass; "Move to…" was not clicked through (same code as the web app) |
| 8b | Drag: move, Ctrl = copy, Alt = menu, sidebar, path bar, opening folders | pass. Drop on the Trash and a folder onto itself were not repeated by mouse. |
| 8c | Drag from Recover and from the Trash | pass |
| 8d | Conflict dialog and Undo after a drop | pass |
| 9 | Delete, Undo, Trash | pass |
| 10 | Empty Trash | pass |
| 11 | Recover Images, restore, same SHA-256 | pass |
| 12 | Types | All, Images and PDFs scanned. The other types use the same code and were not opened one by one. Ctrl+C in Recover and Ctrl+V on the Desktop: pass, same SHA-256. |
| 13 | Overwritten file | pass: a picture that was partly overwritten shows "Damaged" |
| 14 | `evil.html` and `evil.svg` never run | pass |

Also checked: moving, resizing, double-click on the title bar, minimise, maximise and close; a second start brings the
window to the front; size is remembered; audio, video, PDF and the text editor; the temp folder is gone after quitting;
`ss -ltnp` shows no port.

## D2: native integration

`go vet` and `go test -race` are green. Checked in the window:

| Check | Result |
|---|---|
| Five files dragged from Nautilus into an open folder, and onto Music in the sidebar | pass, same SHA-256; a folder among them is skipped with a message (Wayland) |
| Recover scan animates as before | pass, now through a Wails stream |
| Recovered file saved to `~/Downloads` with the native dialog | pass, same SHA-256 |
| Several files saved, Cancel, replacing an existing file | pass |
| Saving over the virtual disk | refused, the disk is unchanged |
| Upload with the native dialog | pass |
| Open With Default App | pass: `xdg-open` (a stand-in in the test) got a read-only copy |
| ≡ menu: Keyboard Shortcuts, About, Reset Virtual Disk…, Quit | pass; Reset made a new disk |
| Ctrl+Q, F11, closing with unsaved text (Cancel, Discard, Save) | pass |
| Notification when the window is minimised; none when it has focus; click brings the window back | pass (with a stand-in for GNOME's notification service) |
| Drag and drop inside the app with Ctrl and Alt | pass, unchanged |
| No open port | pass |

Left open in D1 and done now: "Move to…" through the menu, drop on the Trash and a folder onto itself by mouse, every Recover
type one by one.

## D3: Storage and Source interfaces

`make vet test` (`go vet`, `go test -race`) is green, with new tests for both interfaces. `go test ./...` also finds the
sample sources that the lab generates in `disk/sample_files` and `recovered`; those do not build, as the Makefile says. `cmd/webapp` and the command-line tools
still build. Repeated in the window, with the same results as in D2: upload, "Move to…" with a conflict, Trash and Undo,
every Recover type, the live scan with its notification, Reset Virtual Disk and a scan of the new disk. New on the screen:
"Disk to scan: Virtual disk" on the Recover page.

## D4: packaging

`make deb` builds `bin/files-recovery_1.0.0_amd64.deb` with the packager of Wails 3.1.0.

| Check | Result |
|---|---|
| Contents, owners and modes; `desktop-file-validate` | pass (one hint: Utility and System are both main categories, as the plan asks) |
| `apt-get install -s ./files-recovery_*.deb` | pass: the dependencies resolve on Ubuntu 26.04. This only simulates. |
| Install and remove with `dpkg` in a throwaway root | pass; removing prints where the virtual disk stays |
| Start through the installed `.desktop` file with a new home folder | pass: icon found at 24, 48 and 256 px, welcome dialog, disk created |
| In the packaged program: upload with the native dialog, delete, Recover Images, quit | pass, "Identical"; no open port, temp folder gone |
| The other points of the checklist | not repeated with the package: it has the same code as the builds tested in D1 to D3 |
| Ubuntu 24.04 | **fails**: the program ends at the start if the sandbox of WebKitGTK 6.0 is not allowed. See the next section. |
| `sudo apt install` and `sudo apt remove`, entry in the GNOME app grid | **not done**: they need the administrator password |
| AppImage | **not made**: see NOTES.md, section 16 |

## One package for Ubuntu 22.04 and newer

`make deb` now builds with GTK 3 (NOTES.md, section 17). Tested with the official packages of Ubuntu 22.04 and 24.04, unpacked
into two folders and used as the root of a container, on Xvfb with openbox:

| Check | 22.04 | 24.04 |
|---|---|---|
| Start, welcome dialog, disk created | pass | pass |
| Paste files and a picture from another program | pass | pass |
| Files dropped from another program into a folder and onto the sidebar | pass | pass |
| Drag inside the app: move, and copy with Ctrl | pass | pass |
| Upload and Save to Computer with the native dialogs | pass, same SHA-256 | pass, same SHA-256 |
| Delete, Recover Images with the live scan, restore | pass, "Identical" | pass, "Identical" |
| Video, audio and PDF in the viewer; `evil.html` does not run | pass | pass |
| Maximise, move, F11, second start, Ctrl+Q | pass | pass |
| Wayland (Weston): start, maximise, upload dialog, scan | not run | pass |
| `apt-get install -s` on a clean system | pass | pass (also on 26.04) |

Not done: a real installation, the kernel and desktop of 22.04 and 24.04 (the container ran on the kernel of 26.04), Linux Mint
itself, drag and drop on Wayland with GTK 3.
