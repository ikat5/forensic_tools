# MASTER PROMPT — recovery-lab **Files**
### A copy of Ubuntu's Files app in the browser, on a real ext4 virtual disk, with Trash and a Recover page

> **How to use this file**
> 1. Put this file in the repo as `docs/MASTER_PROMPT.md`. Unzip `design-reference.zip` into `docs/design/`. Also put `docs/design/ubuntu-files-reference.png` there (your screenshot of the real Ubuntu Files app). It is the **look to match**.
> 2. Start **one new Claude Code session per phase** (section 13). Begin every session with:
>    *"Read `docs/MASTER_PROMPT.md` and look at everything in `docs/design/`. Do **Phase N** only. Stop when the Phase N checks pass, then show me the results."*
> 3. Do not skip phases. Each phase ends with `go vet` and `go test` passing.

---

## 1. Goal

Today `recovery-lab` is CLI only: `make lab` builds an ext4 image, and `./recover` pulls deleted files back from it (7/7 files byte-identical in Pass A).

Build **`cmd/webapp`**: a Go web app that **looks and works like Ubuntu 24.04's Files app (Nautilus, Yaru dark)**.

1. **Virtual disk on start.** If `disk/web.img` does not exist, the app creates a 512 MB ext4 image with a normal Ubuntu home (Desktop, Documents, Downloads, Music, Pictures, Public, Templates, Videos). No root, no mount.
2. **Works like Ubuntu Files.** Users create folders and files, upload, drag in, and paste any file type (images, PDFs, docx/xlsx/pptx, zip, audio, video, text, unknown `.bin`). **Ctrl+C, Ctrl+X, Ctrl+V and Ctrl+A** work as in Ubuntu, along with the other shortcuts in 10.4: copy, cut and paste between folders, select all, rename, and so on.
3. **Trash works like Ubuntu.** Delete moves an item to the Trash. In the Trash you can **Restore**, **Delete Permanently** or **Empty** it.
4. **Recover is its own sidebar entry, directly under Trash.** The Recover page has one **file-type dropdown**: *All Files, Images, PDFs, Documents, Spreadsheets, Presentations, Archives, Audio, Video, Other*. Choosing **Images** recovers **every recently deleted image** from the disk and shows them in the normal Files grid, newest first. The user looks through them, finds the one they want, and **Restores** it (or copies it with Ctrl+C and pastes it into any folder). Every other type works the same way.
5. Everything is **Go + plain HTML/CSS/JS**, embedded in one binary with `//go:embed`. No Node, no npm, no framework, no CDN; it works offline.

---

## 2. What already exists (reuse, do not rewrite)

| what | where | notes |
|---|---|---|
| ext4 reader | `internal/ext4/ext4.go:49` `ext4.Open` | read-only |
| recovery engine | `internal/scanner/scanner.go:29-100` `scanner.New(dev, Options{...}).Run()` | `Options`: `DoInode`, `DoJournal`, `DoCarve`, `Verbose`, `OutDir` |
| result type | `internal/report/report.go:25` `report.Result` | `Inode`, `Name` (from dir slack), `SHA256`, `Size`, `Format`, `Category`, `Method`, `OutPath`; has JSON tags |
| file type ID | `filetypes.go:174,228` | unknown types fall back to `unknown/.bin`; a nil filter passes everything |
| image flags | `scripts/setup_lab.sh` | `mke2fs -t ext4 -F -b 4096 -I 256 <img> <N>m` |

**Before any code in Phase 1, check these and write the answers at the top of `docs/NOTES.md`:**
- The exact `Category` and `Format` strings that `filetypes.go` produces. The dropdown mapping in 9.1 must use the real strings.
- Whether `internal/ext4` can read one inode by number (for mtime and size). If it can, use it. If not, use debugfs `stat`.
- `debugfs -V` and `mke2fs -V`. You need e2fsprogs ≥ 1.43 for `mke2fs -d`.
- That `debugfs rm` leaves the deleted inode's extent tree in place, so inode recovery works. (A real kernel delete on ext4 clears it; say this honestly in the About dialog.)

**Never touch `disk/lab.img`.** The CLI lab stays exactly as it is.

---

## 3. The three places a file can be

```
 Ubuntu folders ──Delete──▶ Trash ──Empty / Delete Permanently──▶ freed on ext4
      ▲                       │                                        │
      └──── Restore ──────────┘                                        │
      ▲   (a rename: always perfect)                                   │
      │                                                                ▼
      └──── Restore / Ctrl+C → Ctrl+V ◀── Recover page ◀── dropdown: "Images"
                                     (real forensic scan: inode + journal [+ carving])
```

- **Trash** = soft delete. The file is still allocated, so Restore is always perfect. It works exactly like Ubuntu.
- **Recover** = files that were permanently deleted. The scanner pulls them back. They can be damaged if new files overwrote their blocks, and the UI says so honestly (9.3).
- **Where recovered files live:** choosing a type in the dropdown *recovers* those files into a **host-side recovery folder** (outside the image, under `os.TempDir()`). The Recover page shows that folder as a **read-only virtual folder** (`Recover / Images`). Nothing is written into the image until the user restores or pastes. Writing every recovered file back automatically would overwrite other deleted files the user may still need.

---

## 4. Architecture

```
browser  (index.html + css + js modules, embedded)
   │ fetch /api/...
cmd/webapp           net/http, Go 1.22 pattern routing, thin handlers, //go:embed web
   ├─ internal/vfs        paths, validation, trash, copy/move/paste, state file, generation,
   │                      THE one sync.Mutex that guards every disk operation
   │     └─ internal/disk      debugfs/mke2fs wrapper (exec.Command, never a shell)
   └─ internal/recovery   scanner wrapper, type mapping, scan cache, matching, restore
         └─ internal/scanner (existing) → internal/ext4 (existing, read-only)

disk/web.img          the virtual disk (created on first start)
disk/web-state.json   app metadata kept OUTSIDE the image (writing it inside would overwrite deleted data)
```

---

## 5. The virtual disk (auto-created)

| flag | default | meaning |
|---|---|---|
| `--image` | `disk/web.img` | image path |
| `--size` | `512` | MB, used only when creating |
| `--addr` | `127.0.0.1:8080` | listen address |
| `--reset` | `false` | delete image + state and create fresh |
| `--seed` | `""` | optional host folder; its files are copied into the matching home folders by type when the disk is created (e.g. `disk/sample_files`) |
| `--max-upload` | `200` | MB per request |

On start:
1. If the image is missing (or `--reset`), build a skeleton in a temp dir (`Desktop Documents Downloads Music Pictures Public Templates Videos` + seed files). Then run `mke2fs -t ext4 -F -b 4096 -I 256 -L RecoveryLab -d <skeleton> <img> <size>m` and delete the skeleton.
2. Read the filesystem UUID. If `web-state.json` holds a different UUID, start a new state.
3. Print `Files is running at http://127.0.0.1:8080 (disk: disk/web.img, 512 MB, 498 MB free)`.

Inside the image, `/` is shown as **Home**. Hide `lost+found` and dot-names (Ctrl+H shows dot-names, never `.trash-*`).

---

## 6. Backend

### 6.1 `internal/disk` — debugfs wrapper
- Run **`debugfs -w -f <cmdfile> <img>`** (writes) and `debugfs -f <cmdfile> <img>` (reads). A command file allows several commands per call (`cd "/Pictures"` then `write "/tmp/x" "cat.jpg"`), because debugfs `write` creates in the current directory only.
- **Quote every argument with double quotes. Reject** arguments that contain `"`, `\`, a newline, a carriage return or any control character. **A newline would inject a second debugfs command.** Test it.
- debugfs exits 0 on most errors. Treat any stderr line except the version banner as an error, and match known stdout errors (`File not found`, `already exists`, `No free space`, …). Return typed errors: `ErrNotFound`, `ErrExists`, `ErrNoSpace`, `ErrNotEmpty`.
- Temp files go under `os.TempDir()` only. The project path has a space (`forensic tools`).
- Functions (all take the image path): `Create`, `UUID`, `Usage`, `List(dir)` (via `ls -p` → `/ino/mode/uid/gid/name/size/`), `Stat`, `Mkdir`, `Write(hostPath, dir, name)`, `Dump(path, hostPath)`, `Rename(dir, old, new)` (= `ln` + `unlink` in the same dir; safe for folders too), `MoveFile(srcDir, name, dstDir)` (regular files only), `Remove` (`rm`), `Rmdir`.

### 6.2 `internal/vfs` — the file manager
- **One `sync.Mutex`** around every debugfs call and every scanner run.
- **Generation counter**, increased after every write to the image.
- **Paths:** absolute, `/` = Home, every segment validated, no `..`, depth ≤ 32.
- **Names:** ≤ 200 bytes; letters, digits, space and `. _ - ( ) + , ' & @ #`. No leading `.`. No `"`, `\`, `/` or control characters. Uploads are **sanitized** (bad characters → `_`), not rejected.
- **Trash = in-place hidden rename** (`/Pictures/cat.jpg` → `/Pictures/.trash-<id>`) plus a record `{id, origName, dir, physicalName, inode, isDir, size, trashedAt}` in the state file. This avoids cross-directory moves of folders, which debugfs cannot do safely. Restore renames back (`cat (restored).jpg` if the name is taken). If the parent folder is also in the Trash, ask: *"Restore the folder too?"*
- **Permanent delete / Empty Trash:** for each file, add a **deleted-log** entry `{inode, originalPath, sha256, size, type, deletedAt}`, then `rm`. Folders are emptied depth-first, then `rmdir`.
- **Copy / Cut / Paste (Ubuntu behaviour):**
  - Copy = `Dump` to temp + `Write` (folders recursive). Cut + Paste of files = `MoveFile`. Cut + Paste of folders = recursive copy + permanent delete of the source.
  - Paste into the same folder makes `name (copy).ext`, then `name (copy 2).ext`, … (as in Ubuntu).
  - Name conflict in another folder: the UI shows **Skip / Keep Both / Replace** with "Apply to all" (Keep Both → `name (2).ext`).
  - Paste sources can be live files, **recovered files** (from the Recover page) and trashed files. Pasting a trashed file means "restore to here".
  - Pasting into a folder that is inside itself (cut `/A` → `/A/B`) is refused with a clear error.
- **Text documents:** "New Document → Empty File" creates `Untitled Document.txt`. Saving from the editor = write new + `rm` old (log it), like a real editor.
- **SHA-256** for every file at upload, paste and save time, stored per inode. This is how recovery proves a file is byte-identical.

### 6.3 `disk/web-state.json` (written atomically: temp file + rename)
```json
{ "version": 1, "fsUUID": "…",
  "files":      { "<inode>": { "sha256": "…", "size": 0, "created": "RFC3339", "starred": false } },
  "trash":      [ { "id": "t_8f2a", "origName": "cat.jpg", "dir": "/Pictures", "physicalName": ".trash-t_8f2a",
                    "inode": 0, "isDir": false, "size": 0, "trashedAt": "RFC3339" } ],
  "deletedLog": [ { "inode": 0, "originalPath": "/Pictures/cat.jpg", "sha256": "…", "size": 0,
                    "type": "image", "deletedAt": "RFC3339" } ],
  "restored":   [ "<sha256>" ],
  "recent":     [ "/Documents/report.pdf" ] }
```

---

## 7. HTTP API

Responses are JSON. Errors are `{ "error": "human readable", "code": "not_found|exists|no_space|invalid_name|conflict|stale_scan|…" }` with a matching status.

### Files
| method + path | body / query | does |
|---|---|---|
| `GET /api/disk` | | `{total, free, used, image, uuid, generation}` |
| `GET /api/fs/list` | `?path=` | `{name, path, isDir, size, inode, mtime, type, mime, starred, childCount}` |
| `POST /api/fs/mkdir` | `{path, name}` | |
| `POST /api/fs/upload` | `?path=` multipart `files` (many) | auto-rename on conflict |
| `POST /api/fs/newfile` | `{path, name}` | empty file |
| `PUT /api/fs/content` | `?path=` body ≤ 2 MB | save text |
| `GET /api/fs/raw` | `?path=&download=1` | `http.ServeContent` (Range for video) |
| `GET /api/fs/info` | `?path=` | properties incl. inode + sha256 |
| `POST /api/fs/rename` | `{path, newName}` | |
| `POST /api/fs/paste` | `{dest, op:"copy"\|"cut", sources:[{kind:"fs",path} \| {kind:"recovered",scanId,id} \| {kind:"trash",id}], onConflict:"ask"\|"skip"\|"keep"\|"replace"}` | returns `{done:[…], conflicts:[…]}`; with `ask`, conflicts are returned and nothing is overwritten |
| `POST /api/fs/trash` | `{paths[]}` | → `{ids[]}` for Undo |
| `POST /api/fs/delete` | `{paths[]}` | permanent (Shift+Delete) |
| `POST /api/fs/star` | `{path, starred}` | |
| `GET /api/fs/recent`, `/api/fs/starred`, `/api/fs/search?q=&path=` | | |

### Trash
`GET /api/trash` · `GET /api/trash/raw?id=` · `POST /api/trash/restore {ids[]}` · `POST /api/trash/delete {ids[]}` · `POST /api/trash/empty`

### Recover
| method + path | does |
|---|---|
| `GET /api/recover/types` | counts for the dropdown: `[{key:"image", label:"Images", count:12}, …]` (runs or reuses the scan) |
| `POST /api/recover/scan` `{type, deep}` | recovers that type into the host recovery folder and returns `{scanId, generation, tookMs, items:[…]}`, sorted **most recently deleted first** |
| `GET /api/recover/{scanId}/{id}/raw?download=1` | preview / download |
| `GET /api/recover/{scanId}/{id}/info` | properties (original location, deleted time, method, inode, sha256, status) |
| `POST /api/recover/restore` `{scanId, ids[], to:"original"\|"<folder path>"}` | writes into the image |

Item: `{ id, name, nameSource:"log|dirent|generated", originalPath, type, format, ext, size, sha256, method:"inode|journal|carve", inode, deletedAt|null, status:"identical|damaged|unknown", liveCopyAt|null }`.
If the generation changed since the scan, return **409 `stale_scan`**; the UI rescans by itself.

---

## 8. Recovery logic (`internal/recovery`)

- **One scan per (generation, deep):** `DoInode` + `DoJournal` (+ `DoCarve` when deep), `Verbose:false`, `OutDir = os.TempDir()/recovery-lab-scan-<gen>-<deep>`. The dropdown only filters the cached results, so switching from Images to PDFs is instant. Remove old scan dirs when the generation changes and on shutdown.
- **"Recently deleted" order:** sort by `deletedAt` from the deleted log, newest first. Items with no log entry (unknown or carved) go last.
- **Name:** use the deleted-log name (matched by inode) first, then the scanner's dir-slack `Name`, then `recovered_<inode>.<ext>` / `carved_<offset>.<ext>`.
- **Status:** `identical` = SHA matches the log; `damaged` = inode is in the log but the SHA differs; `unknown` = no log match. **Never call damaged or unknown files a success.**
- **Hide by default** (with a "Show files that still exist" option): items whose SHA belongs to a live or trashed file (`liveCopyAt`), and items already restored.
- **Restore:** copy the selected files out of the scan dir first, then write them to the image. Target `original` = the original folder (recreate missing folders); if the name is taken, use `name (recovered).ext`. Bump the generation once.
- Known engine limit: the scanner de-dups by SHA, so two deleted files with identical content show as one. Say so in Properties.
- docx, xlsx and pptx are zip containers. If the engine reports `zip`, look inside (`word/`, `xl/`, `ppt/`) to sort them under Documents, Spreadsheets or Presentations. Test it.

### 8.1 Dropdown types
| label | key | formats (map from the real `filetypes.go` strings) |
|---|---|---|
| All Files | `all` | everything |
| Images | `image` | jpg, png, gif, bmp, webp, tiff, heic, ico, svg |
| PDFs | `pdf` | pdf |
| Documents | `document` | doc, docx, odt, rtf, txt, md |
| Spreadsheets | `sheet` | xls, xlsx, ods, csv |
| Presentations | `slides` | ppt, pptx, odp |
| Archives | `archive` | zip, rar, 7z, tar, gz, bz2, xz |
| Audio | `audio` | mp3, wav, flac, ogg, m4a |
| Video | `video` | mp4, mkv, avi, mov, webm |
| Other | `other` | everything else, including `unknown/.bin` |

---

## 9. UI — screens (match `docs/design/` exactly)

Design files: **`ubuntu-files-reference.png`** (the real app, the look to copy) · `Main.dc.html` (Documents folder) · `Trash.dc.html` · `Recover.dc.html` (dropdown open) · `Dialogs.dc.html` (right-click menus, dialogs, toasts, paste progress) · `DragDrop.dc.html` (drag of 3 items with badge, folder + sidebar drop highlight, Alt-drop menu, Move to… folder chooser). The `.dc.html` files use a template format: rebuild them as plain HTML/CSS/JS and **do not copy** `{{ }}`, `<sc-for>` or `<sc-if>`. Their `renderVals()` data shows the example content.

### 9.1 Window (same on every screen)
```
┌──────────────────────────┬───────────────────────────────────────────────────────────────────┐
│ 🔍      Files        ≡   │ ‹  ›  [ ⌂ Home / Documents                       ⋮ ]  🔎  ☰|⌄   – ▢ ✕ │ 46px
├──────────────────────────┼───────────────────────────────────────────────────────────────────┤
│ ⌂  Home                  │                                                                   │
│ 🕘 Recent                │  [📁]   [📁]   [📁]   [📁]   [📁]   [PDF]  [XLSX]  [DOCX]  ...       │
│ ★  Starred               │  Holiday Projects Receipts …                                      │
│ 🖧  Network               │                                                                   │
│ 🗑  Trash                │                                                                   │
│ ⟲  Recover               │                                                                   │
│──────────────────────────│                                                                   │
│ 📄 Documents  (selected) │                                                                   │
│ ♪  Music                 │                                                                   │
│ 🖼  Pictures             │                                      ┌──────────────────────────┐ │
│ ⬇  Downloads             │                                      │ “report.pdf” selected (1.2 MB)│
│ 🎞  Videos               │                                      └──────────────────────────┘ │
└──────────────────────────┴───────────────────────────────────────────────────────────────────┘
```
- **Sidebar (≈240px, `#2c2c30`):** header with search button, **"Files"** centered, ≡ menu. Items in this exact order: **Home, Recent, Starred, Network, Trash, Recover**, separator, **Documents, Music, Pictures, Downloads, Videos**. Rows 36px, 15px text, 16px line icons, 12px gap. The active row has a rounded `#3d3d42` background. *Network* opens an "Other Locations"-style page that lists the **Virtual Disk** (`web.img`, ext4, used/free bar).
- **Headerbar (46px):** thin ‹ › arrows (forward dimmed when unavailable); **path bar** (34px, rounded 8px, `#2e2e32`) with a home icon, breadcrumb segments (parents dim, current bold), each clickable, and a ⋮ menu at the right end; search-in-folder button; view button (list/grid) + ⌄ options; three round 24px window buttons (`#ffffff1a`, decorative; ▢ toggles browser fullscreen).
- **Grid view (default):** fixed 102px columns, 52px icons, 14px labels centred, max 3 lines, wrapping inside words like Ubuntu (`overflow-wrap:anywhere`). Folders first, then files, A–Z. Selection = rounded tile tint `#E954203d`. **Floating status bar** at the bottom right: `“report.pdf” selected (1.2 MB)` / `3 items selected (4.1 MB)` / `12 items, free space 298 MB`.
- **List view:** Name | Size | Modified | ★, with sortable column headers.
- **Icons:** draw our own Yaru-style SVGs in `web/icons/` (never copy Yaru files). Orange folder (`#D9531E` back, `#F57F43` front); special-folder glyphs; file pages with coloured type badges (PDF `#d0272e`, DOCX `#2f6fd6`, XLSX `#23894a`, PPTX `#c4501f`, ZIP `#7a6337`, audio `#8e5bd1`, video `#1c71d8`, text/other `#5b5b66`). **Images show real thumbnails** (`<img loading="lazy">`, white 2px frame like Ubuntu).
- **Font:** `Ubuntu, "Ubuntu Sans", Cantarell, system-ui, sans-serif` (local only). **Colours:** window `#1e1e21`, sidebar `#2c2c30`, pathbar `#2e2e32`, popover `#36363b`, text `#ffffffe6`, dim `#ffffff99`, accent `#E95420`, accent behind white text `#C2410C` (better contrast), danger `#c01c28`.

### 9.2 Trash screen
Same window; **Trash** active in the sidebar; the path bar shows a trash icon + "Trash". A bar under the headerbar reads: *"Items in the Trash can be restored. Emptying the Trash deletes them from the disk."* with **[Restore]** (enabled when items are selected) and **[Empty…]** (red text). The grid shows the trashed items with their normal icons. The status bar says `“old-receipt.jpg” selected (1.2 MB) · from Pictures`. In list view the columns are Name | Original Location | Size | Date Deleted. Right-click → Restore From Trash, Delete Permanently…, Properties. Ctrl+C on a trashed file + Ctrl+V in a folder = restore it there.

### 9.3 Recover screen (`#recover/image`)
- **Recover** active in the sidebar. The path bar shows the recover icon + `Recover / Images`, plus a **Rescan** button.
- The bar under the headerbar holds **"Show deleted"** + a **dropdown button** (icon + current type + ⌄, ≥190px wide). Clicking it opens a **popover list** (GTK style, `#36363b`, radius 12px) with *All Files, Images, PDFs, Documents, Spreadsheets, Presentations, Archives, Audio, Video, Other*. Each row has an icon, a label, a **count** and a ✓ on the current one. Choosing a row closes the list and **immediately recovers and shows** all recently deleted files of that type (a spinner shows in the grid while the first scan runs). Next to the dropdown: `12 recovered · most recently deleted first`. On the right: **[Restore All]** (`#C2410C`).
- **Grid:** the same Files grid. Image thumbnails / type icons, the name, and a small dim line `deleted today 01:15`. A **status emblem** sits on the icon's bottom-right corner: green ✓ **Identical**, amber ! **Damaged**, grey ? **Unknown**, with a legend at the bottom left and a tooltip with the full reason.
- **Works like a read-only folder:** click/Ctrl-click/Shift-click/Ctrl+A to select; double-click to preview (image viewer, PDF, text, player); **Ctrl+C then Ctrl+V into any real folder**; drag onto a sidebar folder. Right-click → Open, **Restore to Original Location**, Restore to…, Copy, Download, Properties. Delete/rename/cut are disabled here.
- **Empty result:** "No deleted images found" + a **Deep Scan** button (carving; slower; carved files have no names).
- A dismissible amber note at first use: *"Every file you add can overwrite deleted data. Recover what you need before uploading more."*

### 9.4 Menus, dialogs, toasts (see `Dialogs.dc.html`)
- **Right-click a file:** Open, Open With…, Cut, Copy, Move to…, Copy to…, Rename…, Compress…, Star, Download, Move to Trash, Properties, with the shortcuts shown on the right.
- **Right-click empty space:** New Folder…, New Document ▸ Empty File, Upload Files…, **Paste** (disabled when the clipboard is empty), **Select All**, Show Hidden Files, Properties.
- **Dialogs** (libadwaita style, centered, never `alert`/`confirm`/`prompt`): Empty Trash?, Delete Permanently?, **Replace / Keep Both / Skip** on paste conflicts, Restore the parent folder too?, New Folder / Rename popovers (pre-select the name without the extension, like Ubuntu).
- **Toasts** (bottom center, 5 s): "‘report.pdf’ moved to Trash **Undo**", "Pasted 3 items into Documents **Undo**", "Restored ‘vacation.jpg’ to Pictures **Open Folder**". Errors in red.
- **Operations progress:** a pie button appears in the headerbar during long uploads or pastes, with per-file progress.
- **Properties:** icon/thumbnail, name, type, size, location, created, modified, **inode, SHA-256** (copy button); for recovered files also deleted time, method and status.

---

## 10. UI — behaviour (must feel like Ubuntu)

### 10.1 Selection
Click = select one; Ctrl+click = toggle; Shift+click = range; drag on empty space = rubber-band; click on empty space or Esc = clear; **Ctrl+A** = select all in the current view; type letters = jump to the first name that starts with them.

### 10.2 Clipboard (one app-wide clipboard, kept in `sessionStorage` wrapped in try/catch, plus memory)
- **Ctrl+C** copies the selection, **Ctrl+X** cuts it (cut items fade to 50% until pasted or cancelled with Esc), **Ctrl+V** pastes into the current folder (or into the selected folder if exactly one folder is selected, as in Ubuntu).
- Sources can be files, folders, **recovered files** and **trashed files**. After a cut-paste, the clipboard is cleared; after a copy-paste it stays, so you can paste again.
- **OS clipboard:** Ctrl+V with an image or files on the system clipboard (the `paste` event) uploads them; images get the name `Pasted image 2026-11-30 01-13-00.png`. Ctrl+C also writes the selected names as text to the OS clipboard.
- Paste in the same folder → `name (copy).ext`. Conflicts → dialog. Big pastes → progress.

### 10.3 Mouse: right-click, drag and drop (must match Ubuntu)

**Right-click**
- Right-click on an item that is **not** selected → select only it, then open the item menu. Right-click on an item that **is** selected → keep the whole selection (the menu acts on all of it).
- Right-click on empty space → clear the selection, open the background menu (with **Paste**).
- Right-click on a **folder** adds **Paste Into Folder** (pastes the clipboard into that folder without opening it).
- Right-click on a **sidebar** folder or a **path bar** segment → Open, **Paste Into Folder**, Properties.
- The path bar ⋮ menu also has **Paste** and **Select All**.
- **Move to… / Copy to…** open a folder-chooser dialog (sidebar + folder tree + "New Folder" + [Cancel] [Select]) that pastes into the chosen folder.

**Drag and drop (HTML5 Drag and Drop API)**
- Any selected item can be dragged. Dragging an unselected item selects it first. Dragging a selected item drags **the whole selection**.
- **Drag image:** the item's icon with a count badge when more than one item is dragged (`3`). Use `setDragImage` with an off-screen element.
- **Drop targets:** folders in the grid/list, **sidebar entries** (Home, Desktop, Documents, … and **Trash**), **path bar segments** (drop on "Home" moves up to Home), and empty space in another open folder view.
- **Hover feedback:** the folder under the pointer gets an orange outline + tint; a sidebar row gets the selected-row tint; a cursor badge shows **Move here** or **Copy here (+)**; invalid targets show no badge and `dropEffect = "none"`.
- **Which operation (same as Nautilus):**

  | drag | result |
  |---|---|
  | plain drag inside the virtual disk | **Move** |
  | **Ctrl** + drag | **Copy** |
  | **Shift** + drag | force **Move** |
  | **Alt** + drag, or **right-button** drag where the browser allows | on drop, a small menu: **Move Here / Copy Here / Cancel** |
  | drop on **Trash** in the sidebar | **Move to Trash** (toast with Undo) |
  | drag from **Recover** | always **Copy** (restore a copy to that folder) |
  | drag from **Trash** | **Restore** into the drop folder |
  | drag files from the OS desktop/file manager | **Upload** (copy) |
  | drag an item **out** of the browser to the OS desktop | download it (Chrome: `DownloadURL` data; other browsers: not supported, ignore) |

  Update the badge live as Ctrl/Shift are pressed or released during the drag (`dragover` reads `e.ctrlKey` / `e.shiftKey`).
- **Not allowed:** dropping a folder onto itself or into its own subfolder, dropping onto a file, dropping into Recover, dropping onto the same folder the items are already in (no-op, no toast).
- **Spring-loaded folders:** hovering over a folder (grid, list or sidebar) for **800 ms** while dragging opens it, so you can drop deeper. Leaving it during the drag does not navigate back.
- **Auto-scroll:** when dragging near the top or bottom 40px of the view, scroll it.
- **Esc** during a drag cancels it.
- The internal drag payload is JSON in a custom type `application/x-recovery-lab-items` (`{op, sources:[…]}`), so a drop calls the same `POST /api/fs/paste` as Ctrl+V. **Keyboard, right-click and drag must all go through one `paste()` function** in `clipboard.js`, so they behave identically (conflict dialog, progress, toast, Undo).

**Other mouse actions**
- Double-click opens; single click selects; Ctrl+click and Shift+click as in 10.1; rubber-band on empty space.
- Slow second click on the selected item's name (or F2) = rename.
- Mouse back/forward buttons (`mouseup` with `button` 3/4) go Back/Forward.
- Middle-click on a folder opens it (there are no tabs, so it just opens).

### 10.3a One interaction matrix (all must work)

| action | keyboard | mouse: menu | mouse: drag |
|---|---|---|---|
| Copy | Ctrl+C → Ctrl+V | Copy → Paste / Paste Into Folder / Copy to… | Ctrl+drag, or Alt-drag → Copy Here |
| Move | Ctrl+X → Ctrl+V | Cut → Paste / Paste Into Folder / Move to… | drag, Shift+drag, or Alt-drag → Move Here |
| Select all | Ctrl+A | background menu → Select All, path bar ⋮ → Select All | rubber band |
| Trash | Delete | Move to Trash | drag onto sidebar Trash |
| Restore from Trash | Ctrl+C in Trash → Ctrl+V in a folder | Restore From Trash | drag from Trash to a folder |
| Recover a file | Ctrl+C in Recover → Ctrl+V | Restore to Original Location / Restore to… | drag from Recover to a folder |
| Rename | F2 | Rename… | slow second click |
| Undo | Ctrl+Z | toast **Undo** | — |

### 10.4 Keyboard (all of these)
Enter open · Backspace / Alt+← back · Alt+→ forward · Alt+↑ parent · Alt+Home home · Ctrl+L edit the path as text · Ctrl+F search · Ctrl+A select all · Ctrl+C / Ctrl+X / Ctrl+V · F2 rename · Delete trash · Shift+Delete delete permanently · Ctrl+Shift+N new folder · Ctrl+H hidden files · Ctrl+1 / Ctrl+2 list/grid · Ctrl+Z undo the last trash/move/rename/paste · Alt+Enter properties · Esc close menu/clear. Do not handle keys while a text input has focus (except Esc/Enter).

### 10.5 Routing
Hash routes `#/Documents`, `#trash`, `#recover/image`, `#network` so Back/Forward, reload and bookmarks work.

---

## 11. Frontend code layout
```
cmd/webapp/web/
  index.html            shell
  css/style.css         variables + all components
  icons/*.svg
  js/app.js             boot, router, global shortcuts
  js/api.js             fetch wrapper, errors → toast
  js/clipboard.js       app clipboard + OS paste + the ONE paste() used by keys, menus and drops
  js/dnd.js             drag sources, drop targets, modifier keys, badge, spring-loading, auto-scroll
  js/ui/folderchooser.js  Move to… / Copy to… dialog
  js/selection.js       click / ctrl / shift / rubber band / Ctrl+A
  js/views/files.js     grid + list
  js/views/trash.js
  js/views/recover.js   dropdown + results
  js/views/network.js
  js/ui/sidebar.js pathbar.js contextmenu.js dropdown.js dialogs.js toast.js progress.js viewer.js editor.js upload.js statusbar.js
```
ES modules, no build step, each file < 400 lines.

---

## 12. Rules that must hold
- **Security:** bind `127.0.0.1` by default; never use a shell; validate names and paths; `http.MaxBytesReader`; reject debugfs arguments with `"`, `\` or newlines.
- **Stored XSS:** every raw/download response sends `X-Content-Type-Options: nosniff` and `Content-Security-Policy: sandbox; default-src 'none'; img-src 'self'; media-src 'self'`. Serve inline only for png, jpeg, gif, webp, bmp, pdf, text/plain, audio/*, video/*. Everything else, **including SVG and HTML**, is `Content-Disposition: attachment` (`filename*=UTF-8''…`).
- **One mutex** for all debugfs calls and scans; bump the generation after every write.
- **Temp files** only under `os.TempDir()`, cleaned up.
- **Honest recovery:** never label damaged/unknown files as recovered successfully.
- `disk/lab.img` is never touched; `go test ./...` for the CLI stays green.
- Go 1.22+, standard library (plus `golang.org/x/...` only if really needed). Doc comments on exported functions.

---

## 13. Build phases (one Claude Code session each; each ends green)

**Phase 0 — Setup.** Copy this file and the design files into `docs/`. Write `docs/NOTES.md` with the section 2 findings. *Check:* `go build ./...`.

**Phase 1 — `internal/disk`.** The 6.1 wrapper + tests: create with skeleton → mkdir → write `My Photo (1).jpg` → list → rename a folder → rm → **scanner finds it with the same SHA**. Names with `"` or a newline are rejected. `t.Skip` if debugfs is missing. *Check:* `go test ./internal/disk/ -v`.

**Phase 2 — `internal/vfs`.** Paths, names, trash/restore (a file, a folder, and a child of a trashed folder), permanent delete + log, **copy/cut/paste incl. `(copy)` naming, conflicts (skip/keep/replace), folder-into-itself refusal**, text save, state file, generation. *Check:* `go test ./internal/vfs/ -race -v`.

**Phase 3 — `internal/recovery`.** Type mapping (incl. docx-inside-zip), scan cache, recently-deleted ordering, naming, status, hiding live copies, restore to original / to a folder. One test: upload jpg + pdf + docx + xlsx + mp3 + bin → trash → empty → type `image` → only the jpg → restore → bytes match. *Check:* `go test ./internal/recovery/ -v`.

**Phase 4 — `cmd/webapp` API.** Flags, auto-create disk, all section 7 routes (incl. `/api/fs/paste` with recovered and trash sources), error JSON, security headers, `httptest` end-to-end test. *Check:* `go test ./cmd/webapp/ -v` + the curl script in 14.

**Phase 5 — Frontend: Files window.** The exact window from 9.1 (compare side by side with `ubuntu-files-reference.png`), sidebar, path bar, grid + list, status bar, icons + thumbnails, navigation + routing, selection (10.1), **clipboard (10.2)**, **right-click + drag and drop exactly as in 10.3 and every row of the 10.3a matrix**, Move to… / Copy to… folder chooser, right-click menus, New Folder/Document, rename, Properties, upload (picker, drag, OS paste, progress), toasts, keyboard (10.4). *Check:* browser checklist 1–8d (8c needs Phase 6, so check it there).

**Phase 6 — Frontend: Trash + Recover.** 9.2 and 9.3: Trash bar, restore/empty dialogs, **Recover dropdown with counts**, recovered grid with emblems, preview, restore/restore all, Ctrl+C from Recover → Ctrl+V in a folder, Deep Scan, stale-scan auto rescan. *Check:* browser checklist 9–14.

**Phase 7 — Polish.** Image viewer (←/→), text editor (Ctrl+S), audio/video player, Ctrl+Z undo, drag-move, Recent/Starred/Search, Network page, `Makefile` (`web:` → `go build -o webapp ./cmd/webapp`, `serve:` → `./webapp`), `.gitignore` (`/webapp`, `disk/web.img`, `disk/web-state.json`), README with screenshots. *Check:* everything in section 14.

---

## 14. Verification

```bash
go vet ./... && go test ./... -race
make web && ./webapp --reset --seed disk/sample_files
# second terminal
curl -s localhost:8080/api/disk
curl -s -F files=@disk/sample_files/vacation.jpg "localhost:8080/api/fs/upload?path=/Pictures"
curl -s -X POST localhost:8080/api/fs/trash -d '{"paths":["/Pictures/vacation.jpg"]}'
curl -s -X POST localhost:8080/api/trash/empty
curl -s localhost:8080/api/recover/types                               # image: 1
curl -s -X POST localhost:8080/api/recover/scan -d '{"type":"image"}'  # vacation.jpg, status identical
curl -s -X POST localhost:8080/api/recover/restore -d '{"scanId":"<id>","ids":["<id>"],"to":"original"}'
curl -s -o back.jpg "localhost:8080/api/fs/raw?path=/Pictures/vacation.jpg"
sha256sum disk/sample_files/vacation.jpg back.jpg                      # must match
```

**Browser checklist** (`http://127.0.0.1:8080`):
1. First start creates the disk. The window looks like `ubuntu-files-reference.png`: sidebar order Home, Recent, Starred, Network, Trash, **Recover**, then Documents, Music, Pictures, Downloads, Videos.
2. Create `Holiday 2026` (Ctrl+Shift+N); drag in jpg, png, pdf, docx, xlsx, pptx, zip, mp3, mp4 and a `.bin`.
3. **Ctrl+A** selects all; the status bar shows the count and size.
4. **Ctrl+C** three files → open Documents → **Ctrl+V**: they appear, with a toast. Ctrl+V again in the same folder → `(copy)` names.
5. **Ctrl+X** a file (it fades) → Ctrl+V in another folder: it moves. Paste a same-named file → Replace/Keep Both/Skip dialog.
6. Paste a screenshot from the OS clipboard → `Pasted image ….png`.
7. F2 rename; Properties shows inode + SHA-256; reload keeps the folder.
8. Right-click menus match `Dialogs.dc.html`; Paste is greyed out when the clipboard is empty.
8a. **Mouse copy/move:** right-click a file → Copy → right-click a folder → **Paste Into Folder**. Right-click → Cut → open another folder → right-click empty space → Paste. Right-click → **Move to…** → choose Music → Select.
8b. **Drag:** select 3 files, drag them onto a folder (badge `3`, "Move here") → moved. Hold **Ctrl** while dragging → badge changes to "Copy here (+)" → copied. Drag onto **Documents in the sidebar** and onto **Home in the path bar** → moved there. Hover over a folder for 1 s while dragging → it opens. Drag a folder onto itself → not allowed. Drag a file onto sidebar **Trash** → trashed with Undo. **Alt**+drag → Move Here / Copy Here / Cancel menu.
8c. Drag a recovered image from Recover onto Pictures → a copy is restored. Drag an item from Trash onto Desktop → restored there.
8d. Every copy/move above shows the same conflict dialog, progress and Undo toast as Ctrl+C / Ctrl+V.
9. Delete → toast Undo works → Trash shows it → Restore puts it back.
10. Trash `Holiday 2026` → Empty Trash (dialog).
11. **Recover → dropdown → Images**: all the deleted images appear, newest first, with ✓ emblems. Select one → Restore to Original Location → it is back in `Holiday 2026` and the hash matches.
12. Dropdown → **PDFs**, **Documents**, **Spreadsheets**, **Presentations**, **Archives**, **Audio**, **Video**, **Other**: each shows only its type. Recover a docx with **Ctrl+C → Ctrl+V into Desktop**.
13. **Overwrite test:** permanently delete a big image, fill the disk with a large upload, Recover → Images: the old image shows ! Damaged or is missing, never ✓.
14. Uploading `evil.html` / `evil.svg` and opening its raw URL downloads it and never runs it.
