# Progress of the desktop app

Plan: [DESKTOP_APP_PROMPT.md](DESKTOP_APP_PROMPT.md). Decisions and WebKitGTK findings: [NOTES.md](NOTES.md), section 13 onwards.

| Phase | State |
|---|---|
| D1 Desktop shell | done |
| D2 Native integration | next |
| D3 Storage and Source interfaces | open |
| D4 Packaging | open |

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
