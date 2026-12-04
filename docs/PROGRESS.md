# Progress of the desktop app

Plan: [DESKTOP_APP_PROMPT.md](DESKTOP_APP_PROMPT.md). Decisions and WebKitGTK findings: [NOTES.md](NOTES.md), section 13 onwards.

| Phase | State |
|---|---|
| D1 Desktop shell | done |
| D2 Native integration | done |
| D3 Storage and Source interfaces | done |
| D4 Packaging | next |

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

`go vet` and `go test ./... -race` are green, with new tests for both interfaces. `cmd/webapp` and the command-line tools
still build. Repeated in the window, with the same results as in D2: upload, "Move to…" with a conflict, Trash and Undo,
every Recover type, the live scan with its notification, Reset Virtual Disk and a scan of the new disk. New on the screen:
"Disk to scan: Virtual disk" on the Recover page.
