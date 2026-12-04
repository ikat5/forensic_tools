# DESKTOP APP PROMPT — turn the recovery-lab website into an Ubuntu desktop program

> Save as `docs/DESKTOP_APP_PROMPT.md`. Use it **after** the website from `docs/MASTER_PROMPT.md` works.
> Start Claude Code with:
> *"Read `docs/MASTER_PROMPT.md` and `docs/DESKTOP_APP_PROMPT.md`. Do Phase D1 to D4 in order. After each phase run its checks, fix failures, update `docs/PROGRESS.md` and commit."*

---

## 1. Goal

Today the app is a website: `./webapp` starts a server on `127.0.0.1:8080` and the user opens a browser.
Change it into a **desktop program** called **Files Recovery**:

- It opens in **its own window**: no browser, no URL, no open port.
- It is started from the Ubuntu app grid (icon + `.desktop` file) or from the terminal (`files-recovery`).
- It has **exactly the same features and look** (everything in `MASTER_PROMPT.md` and `docs/design/`).
- It keeps working on the **virtual disk** for now. Section 6 prepares the code so a later version can work on the real Ubuntu system **without rewriting the UI**.

## 2. Technology: Wails v3

- Use **Wails v3** (Go backend + the existing HTML/CSS/JS shown in the system's native WebView). On Linux it uses **GTK4 + WebKitGTK 6.0** and needs **Go 1.26+**.
- Run `wails3 setup` / `wails3 doctor` first and install the Ubuntu packages it asks for. Write the exact list into `README.md`.
- **Pin an exact Wails version** in `go.mod`, not `@latest`.
- Read the Wails v3 docs for anything below whose exact API name you are not sure of. Do not guess API names.
- Do **not** use Electron, Node or a frontend framework. The frontend stays plain ES modules.

## 3. What stays, what changes

| part | keep or change |
|---|---|
| `internal/disk`, `internal/vfs`, `internal/recovery`, `internal/scanner`, `internal/ext4` | **Keep unchanged** |
| `cmd/webapp/web/**` (HTML/CSS/JS, icons) | **Keep**, move to `frontend/` (small edits below) |
| `cmd/webapp` HTTP handlers | Keep the code and serve it **inside** the Wails asset server (no TCP port). Keep the `httptest` tests. |
| `--addr 127.0.0.1:8080` flag, browser launch | **Remove** from the desktop build |
| Scan event stream (SSE) | Move to **Wails events or streams** (section 4.3) |
| Upload `<input type=file>` and "Save recovered file to…" | Native GTK file dialogs (section 4.4) |
| Decorative window buttons (– ▢ ✕) | **Real** window controls (section 4.2) |
| `disk/web.img`, `disk/web-state.json` | Move to the user's data folder (section 4.5) |

The old `cmd/webapp` web server **stays buildable** as a developer tool (`make web`) so the existing browser tests keep working.

## 4. Build details

### 4.1 New layout
```
cmd/files-recovery/main.go     Wails app: window, services, menus
internal/app/                   NEW: one "service" struct per area (Files, Trash, Recover, Disk)
                                that calls vfs/recovery. Used by BOTH the Wails bindings and
                                the old HTTP handlers, so logic lives in one place.
frontend/                       the existing web/ folder (index.html, css, js, icons)
build/linux/                    .desktop file, icon (256 px PNG + SVG), packaging config
```

### 4.2 Window
- Title "Files Recovery", default size 1290×760, minimum 900×560, remembers size/position between runs.
- **Frameless window**, because the app already draws its own Ubuntu-style headerbar (like GNOME apps). Make the headerbar the drag area (Wails' draggable CSS property) and exclude the buttons and path bar from it. Double-click on the headerbar maximizes/restores.
- Wire the three round buttons to real **minimize / maximize-restore / close**.
- Single instance: starting the app again focuses the open window.
- Keyboard shortcuts from `MASTER_PROMPT.md` 10.4 keep working; also add Ctrl+Q (quit) and F11 (fullscreen).

### 4.3 Backend ↔ frontend calls
Do it in two steps so the app works at every commit:
1. **D1:** serve the existing `http.Handler` (all `/api/...` routes + the embedded frontend) through the Wails asset server. The frontend's `fetch('/api/...')` calls keep working **without any port**.
2. **D2:** replace the scan **SSE** stream with Wails **events** (or Wails streams if events don't fit), with the same payloads as now (`stage`, `progress`, `found`, `verify`, `done`). `player.js` changes only where it subscribes. Keep everything else on `fetch` unless something doesn't work in WebKitGTK; if it doesn't, move that call to a bound Go method and note why in `docs/NOTES.md`.

### 4.4 Native desktop features
- **Upload Files…** / New-file pickers → the native GTK file dialog (multi-select). Drag-and-drop of files from Nautilus into the window → use Wails' file-drop support and the **real file paths** (no browser upload; read the files from disk in Go).
- **Download** / "Save a copy to…" for recovered files → the native save dialog. The default folder is `~/Downloads`; refuse to save inside the virtual disk image file.
- **Open With → default app**: write to a temp file and open it with the system default app (xdg-open style through Wails' browser/open API).
- **Notifications** (optional): "Scan finished: 9 images found" when the window is not focused.
- **Menu** (the existing ≡ menu): About Files Recovery (version, licence, the honest note about real ext4), Keyboard Shortcuts, Reset Virtual Disk… (confirm dialog), Quit.

### 4.5 Where data lives (XDG)
- Virtual disk: `~/.local/share/files-recovery/virtual-disk.img` (512 MB, created on first start exactly as before).
- State: `~/.local/share/files-recovery/state.json`. Settings (window size, explainer hidden): `~/.config/files-recovery/settings.json`.
- Temp and scan folders: `os.TempDir()/files-recovery-*`, removed on quit.
- First start shows a small welcome dialog: "Creating your 512 MB virtual disk…" with progress. Every file action happens **inside this disk**, never on the user's real files.
- Keep the old flags as hidden developer options: `--image`, `--size`, `--reset`, `--seed`.

### 4.6 Install and package
- `make app` → `go build`/`wails3 build` → `bin/files-recovery`.
- `make deb` → a `.deb` (Wails' packaging, or nfpm if Wails' option is missing) that installs:
  - `/usr/bin/files-recovery`
  - `/usr/share/applications/files-recovery.desktop` (Name=Files Recovery, Categories=Utility;System;FileTools;, Icon=files-recovery, StartupWMClass set so the dock shows the right icon)
  - icons in `/usr/share/icons/hicolor/{256x256,scalable}/apps/`
  - dependencies: the runtime libraries `wails3 doctor` lists, plus `e2fsprogs` (debugfs/mke2fs).
- Optionally also an **AppImage** if Wails supports it.
- **Icon:** an original orange folder with a circular "restore" arrow (Yaru-like colours; draw our own, don't copy Yaru).

## 5. Rules
- Same honesty, safety and accessibility rules as `MASTER_PROMPT.md` section 12.
- No network access is needed or used. Nothing listens on a TCP port in the desktop build.
- Keep Content-Security-Policy / safe-preview rules for user files shown in the window. **Uploaded HTML/SVG must never run** inside the app window.
- Never touch `disk/lab.img` or the CLI.

## 6. Prepare for the real-Ubuntu version (do this now; it saves a rewrite later)
Put two interfaces between the UI and the disk:
```go
// Storage is where files live. Now: VirtualDisk (debugfs on the image). Later: RealHome ($HOME + freedesktop Trash).
type Storage interface {
    List(dir string) ([]Entry, error); Stat(p string) (Entry, error)
    Mkdir(dir, name string) error; Create(dir, name string, r io.Reader) (Entry, error)
    Open(p string) (io.ReadCloser, error); Rename(p, newName string) error
    Copy(src, dstDir string, onConflict Conflict) (Entry, error); Move(src, dstDir string, onConflict Conflict) (Entry, error)
    Trash(p string) (TrashItem, error); ListTrash() ([]TrashItem, error)
    Restore(id string) (Entry, error); DeletePermanently(idOrPath string) error
    Usage() (total, free uint64, err error)
}
// Source is what the recovery engine scans. Now: ImageSource (the virtual disk file).
// Later: DeviceSource (/dev/sdXN through a pkexec read-only helper) and an "image first" copy.
type Source interface { ReaderAt() (io.ReaderAt, int64, error); Describe() SourceInfo; Close() error }
```
- `internal/app` services talk **only** to these interfaces. `VirtualDisk` and `ImageSource` wrap today's code.
- Add a hidden `--storage=virtual` flag (the only value for now) and a `Source` picker stub in Recover that lists just "Virtual disk". Later versions add "This computer" and USB drives here.
- Unit-test both interfaces with the virtual disk so a future `RealHome` can reuse the same tests.

## 7. Phases

**D1 — Desktop shell.** Wails v3 project, `internal/app` services, the existing handler served inside the app (no port), XDG data paths, a frameless window with a working drag area and real window buttons, single instance. *Check:* `make app`, launch, and the whole browser checklist from `MASTER_PROMPT.md` section 14 passes **inside the app window**; `ss -ltnp` shows no listening port.

**D2 — Native integration.** Scan events via Wails events/streams; native open/save dialogs; file drop from Nautilus with real paths; Open With default app; About/Reset/Quit menu; notifications; shortcuts (Ctrl+Q, F11). *Check:* drag 5 files from Nautilus into the window → uploaded; Recover → scan animates as before; save a recovered file to `~/Downloads` with the native dialog.

**D3 — Storage/Source interfaces.** Section 6 refactor with tests. No visible change. *Check:* `go test ./... -race` green; the app behaves exactly as in D2.

**D4 — Packaging.** Icon, `.desktop`, `make deb` (+ AppImage if available), README install guide (Ubuntu 24.04+). *Check:* `sudo apt install ./files-recovery_*.deb` → "Files Recovery" appears in the app grid with its icon → opens → creates the virtual disk on first start → full checklist passes → `sudo apt remove files-recovery` removes the app and leaves `~/.local/share/files-recovery` (tell the user where it is).
