# NOTES — recovery-lab Files (web app)

Phase 0 findings for MASTER_PROMPT.md section 2. Checked 2026-11-30 against commit `8d6934f`.

## 1. `Category` and `Format` strings from `internal/filetypes/filetypes.go`

`report.Result` carries three type fields: `Category` (enum), `Ext` (extension), `Format` (signature `Name`).

**Category** (`filetypes.Category`, lines 18-25): `image`, `video`, `audio`, `document`, `archive`, `code`, `database`, `unknown`.

**Registry** (lines 42-81), as `Format` / `Ext` / `Category`:

| Format | Ext | Category |
|---|---|---|
| `JPEG` | `jpg` | image |
| `PNG` | `png` | image |
| `GIF` | `gif` | image |
| `BMP` | `bmp` | image |
| `TIFF-LE`, `TIFF-BE` | `tif` | image |
| `WEBP` | `webp` | image |
| `HEIC` | `heic` | image |
| `ICO` | `ico` | image |
| `MP4` | `mp4` | video |
| `MKV/WEBM` | `mkv` | video |
| `AVI` | `avi` | video |
| `MOV` | `mov` | video |
| `FLV` | `flv` | video |
| `MP3-ID3` | `mp3` | audio |
| `FLAC` | `flac` | audio |
| `WAV` | `wav` | audio |
| `OGG` | `ogg` | audio |
| `M4A` | `m4a` | audio |
| `PDF` | `pdf` | document |
| `OOXML` | `docx` | document |
| `MS-OLE` | `doc` | document |
| `RTF` | `rtf` | document |
| `ZIP` | `zip` | archive |
| `GZIP` | `gz` | archive |
| `RAR` | `rar` | archive |
| `7Z` | `7z` | archive |
| `XZ` | `xz` | archive |
| `BZIP2` | `bz2` | archive |
| `SQLite` | `sqlite` | database |

Fallbacks in `Identify` (line 174): text → Format `text/source`, Category `code`, Ext one of
`go py js ts java c cpp rs php rb sh html css sql json yaml md txt`. Anything else → Format `unknown`,
Ext `bin`, Category `unknown`.

**Gotchas that the dropdown mapping (MASTER_PROMPT 8.1) must handle:**
- **Map by `Ext`, not by `Category`.** The engine's categories do not match the dropdown:
  plain text (`txt`, `md`, `csv`) is Category `code`, not `document`; xlsx/pptx are `document`.
- **Every `PK\x03\x04` file identifies as `OOXML` / `docx` / `document`**, because OOXML (line 68)
  is checked before ZIP (line 73). So a real `.zip` is reported as docx unless a name is known.
- When a dir-slack name is known, `scanner.extract` (scanner.go:194-201) replaces `Ext` with the
  name's extension and `Category` with `CategoryForExt`, but **`Format` stays the magic name**
  (a `.zip` or `.xlsx` with a name still has Format `OOXML`). Phase 3 must open every `PK` file
  and look for `word/`, `xl/`, `ppt/` to choose Documents / Spreadsheets / Presentations / Archives.
- **No signature at all** for: svg, xls, ppt (`MS-OLE` → `doc`), odt/ods/odp (they are zips),
  csv, tar, webm (reported as `mkv`), and mp3 without an ID3 tag (→ `unknown`).
  Without a name these fall to Other / text. With a log or dirent name, use the name's extension.
- `report.Method` strings are `deleted-inode`, `journal-ghost`, `signature-carve`.
  The API item uses `inode|journal|carve`, so map them.
- Scanner output layout: `<OutDir>/<category>/<name>`; nameless files are `inode_<n>.<ext>` /
  `carved_blk<n>.<ext>` (not `recovered_<inode>` as MASTER_PROMPT 8 suggests; the web layer
  picks its own display name anyway).

## 2. Can `internal/ext4` read one inode by number?

**Yes.** `dev.GroupDescs()` then `dev.ReadInode(num, gds)` (`ext4.go:284`) returns `*ext4.Inode`
with `Mode`, `Size()`, `Atime`, `Ctime`, `Mtime`, `Dtime`, `LinksCount`, `Flags`.
Use it for mtime and size; no need to call debugfs `stat`. `Dtime` is also set by `debugfs rm`
(see 4), so it can back up the deleted-log `deletedAt` when a log entry is missing.

## 3. Tool versions

```
go version go1.26.8 linux/amd64      (go.mod: go 1.22)
debugfs 1.47.2 (1-Jan-2025)
mke2fs  1.47.2 (1-Jan-2025)
```
e2fsprogs ≥ 1.43 needed for `mke2fs -d`: **OK**. Tested:
`mke2fs -q -t ext4 -F -b 4096 -I 256 -L RecoveryLab -d <skel> web.img 64m` works without root.
Note: `-d` copies the host uid/gid of the skeleton (dirs showed uid 1000); files written by
`debugfs write` get uid 0. Harmless, but do not show uid/gid in the UI as meaningful.

## 4. Does `debugfs rm` keep the deleted inode's extent tree?

**Yes, verified** on a scratch 64 MB image (never `disk/lab.img`):
1. `debugfs -w -f` with `cd "/Pictures"` + `write "<host>/cat.jpg" "cat.jpg"` → inode 15
   (`ls -p` line: `/15/100664/0/0/cat.jpg/300006/`). Same for `/Documents/doc.pdf` → inode 16.
2. `rm "/Pictures/cat.jpg"`, `rm "/Documents/doc.pdf"`.
3. `stat <15>` after rm: `Links: 0`, `dtime` set, **`EXTENTS: (0-73):2099-2172` still there**,
   size still 300006. `ls -d "/Pictures"` still shows `<15> cat.jpg` in dir slack.
4. `go run ./cmd/recover -image web.img -want everything -no-carve` → both files found by
   `deleted-inode` with names `cat.jpg` / `doc.pdf`, **SHA-256 byte-identical** to the originals.

**Honesty note for the About dialog:** a real kernel delete on ext4 zeroes the extent tree in
the inode, so inode recovery would not work on a real disk; only journal ghosts and carving would.
This app deletes with `debugfs rm`, which leaves the extent tree, so inode recovery works here.

## 5. Design files (`docs/design/`)

- `ubuntu-files-reference.png`: real Nautilus, Yaru dark, Documents folder. This is the look to match.
- `Main`, `Trash`, `Recover`, `Dialogs`, `DragDrop` `.dc.html`: template format (`{{ }}`,
  `<sc-for>`, `<sc-if>`, `renderVals()`, `support.js`). Rebuild as plain HTML/CSS/JS; do not copy
  the template syntax.
- They load the Ubuntu font from **Google Fonts**. The app must not: no CDN, works offline.
  Use the local font stack only.

## 5a. debugfs quirks found in Phase 1 (handled in `internal/disk`)

- Errors go to **stderr**, exit code is 0. The only harmless stderr line is the banner `debugfs 1.47.2 (…)`.
- A command file keeps running after an error. If `cd "/Missing"` fails, the next `write` lands in `/`.
  `disk.Write` therefore stats the folder first.
- `ln src dst` where `dst` is an existing folder links **inside** that folder. `Rename`/`MoveFile`
  check that `dst` is absent first.
- `unlink` of a missing name reports `No free space in the directory` (wrong). Sources are stat'ed first.
- A `write` that runs out of space prints `Could not allocate block` but **leaves a truncated entry**
  with the full size. `disk.Write` removes it and returns `ErrNoSpace`.
- `rm` on a folder: `rm: file is a directory`. `rmdir` on a non-empty folder: `rmdir: directory not empty`.
- `mke2fs -d` copies the skeleton's host uid/gid; `debugfs write` files are uid 0.
- `disk.Create` refuses to overwrite an existing file; `--reset` must delete the image first.

## 6. Other

- `docs/webapp-plan.md` is an older, smaller plan from a previous session. `MASTER_PROMPT.md` replaces it.
- `disk/lab.img` was not touched in Phase 0.
- **`go build ./...` fails while lab data exists.** `make lab` / `./recover` write a sample
  `server.go` (deliberately invalid Go) into the gitignored `disk/sample_files/` and
  `recovered/code/`, and `./...` tries to compile them. The Makefile already scopes to
  `./cmd/... ./internal/...` for this reason. Phase 0 was checked with that scope.
  MASTER_PROMPT section 14 (`go vet ./... && go test ./...`) hits the same problem; Phase 7
  should either use the scoped form or make the lab write the sample as `server.go.txt`.
  **Phase 7 decision:** use the scoped form (`make vet test`). Renaming the sample would change the
  lab and need `make lab`, which rewrites `disk/lab.img`.

## 7. Phase 2 decisions (`internal/vfs`)

- **Trash records have one extra field, `physDir`**: where `.trash-<id>` sits now. It equals `dir` except while a
  parent folder is also in the Trash. This makes "child of a trashed folder" unambiguous (two trashed folders can
  share an original path). `Restore(ids, withParents)` returns `ErrParentTrashed` unless `withParents` is set.
- **Paste with `ask`** pastes the items that do not conflict and returns the rest in `conflicts` (nothing is
  overwritten). The UI re-sends only the conflicting items with `skip`/`keep`/`replace`.
- **Paste source kinds**: `fs`, `trash` (restore to here), `host` (an absolute host file + name). Phase 3/4 turn a
  `{kind:"recovered", scanId, id}` source into a `host` source, so recovered files use the same `Paste`.
- **Cut of a folder** = copy + permanent delete, as specified. Trashed items inside it are carried along and their
  records follow. A plain copy never copies trashed items. Moved files under a cut folder appear in the deleted log
  (their old inodes are freed); recovery hides them because their SHA matches a live file.
- **Replace** permanently deletes (and logs) the existing item first. Replacing a folder that contains the source
  is refused (`ErrIntoItself`).
- `NewFile` and `Upload` pick `name (2).ext` on conflict; `Mkdir` and `Rename` return `ErrExists`.
- `List` reads mtimes with `internal/ext4` (one file read per inode, not one debugfs run). `childCount` is not
  computed yet (Phase 4).
- Generation is in memory only; it bumps once per call that wrote to the image, never for reads or failed checks.
- The state file temp (`web-state.json.*.tmp`) is in `disk/`, not `os.TempDir()`: an atomic rename needs the same
  filesystem.
- Not done in Phase 2 (later phases): `recent` and `restored` are kept in the schema but not filled; no public
  raw/dump or disk-usage method yet; Phase 3 must run the scanner under the vfs mutex (add a locked hook then).

## 8. Phase 3 decisions (`internal/recovery`)

- **Important finding: debugfs reuses freed inodes and blocks lowest-first.** The first file written after a delete
  usually takes a deleted file's inode, and that deleted file is then gone (not even "damaged": its inode is live
  again). So: `Restore` and `Sources` copy every selected file out of the scan folder *before* writing, and
  restoring several files in one call is safe; restoring them one by one loses some. The amber note in 9.3
  ("Every file you add can overwrite deleted data") is literal here. Phase 6 should make Restore All one call.
- Scan = inode + journal passes (+ carving when deep), run under the vfs mutex (`vfs.WithLock`). One scan per
  (generation, deep); the type only filters. Scan folders are `os.TempDir()/recovery-lab-scan-<gen>-<deep>-<rand>`
  (random suffix so two runs never share one); stale ones are removed on the next scan and on `Close`.
  debugfs does not write the jbd2 journal, so the journal pass finds nothing on this disk; it stays on for honesty.
- **Status**: SHA match with any deleted-log entry → `identical` (log name, path, time); else inode in the log →
  `damaged`; else `unknown`. Name order: log, then dir-slack (`dirent`, sanitized), then
  `recovered_<inode>.<ext>` / `carved_<byte offset>.<ext>`.
- **Order**: `deletedAt` newest first; items with no log entry last, A-Z. Item ids are `1..n` in that order and
  only valid with their `scanId`.
- **Type**: every `PK\x03\x04` file is opened: `word/` → document, `xl/` → sheet, `ppt/` → slides, ODF
  `mimetype` → odt/ods/odp, anything else (or a damaged zip) → archive. Otherwise the known name's extension, else
  the engine's extension, through `vfs.TypeOf`.
- **Hidden by default**: SHA belongs to a live or trashed file (`liveCopyAt`, from `vfs.Hashes`, which also hashes
  seeded files once), or was restored (`state.restored`). Restores via `vfs.Import` and pastes of `host` sources
  mark the SHA restored; deleting that file again unmarks it, so it shows up in later scans.
- `Restore(..., "original")` recreates missing folders; an item with no known location goes to Home.
  A taken name becomes `name (recovered).ext`. One call = one generation bump.
- `Sources(scanId, ids)` gives `vfs.Source{Kind:"host"}` values for `/api/fs/paste` with recovered sources.
- Any use of a scan after the generation changed returns `ErrStaleScan` (409 `stale_scan` in Phase 4).
- Not done: the "identical content shows as one item" note in Properties (Phase 6 UI).

## 9. Phase 4 decisions (`cmd/webapp`)

- **The section 14 curl script conflicts with `--seed disk/sample_files`.** The seed already puts `vacation.jpg`
  in Pictures, so the upload becomes `vacation (2).jpg`, the trash call deletes the *seeded* copy, and its bytes
  still exist live, so section 8 hides it by default: `types` shows `image: 0`. With `"showExisting":true` the item
  is there (`identical`, `liveCopyAt: "/Pictures/vacation (2).jpg"`), restores, and the SHA matches. Without
  `--seed` every comment in the script holds literally. Phase 7 should change the script (drop `--seed`, or
  upload a file the seed does not have).
- **Extra guard (not in the spec):** a write request with a foreign `Origin`, or any request whose `Host` is not
  loopback while listening on loopback, gets `403 forbidden`. Without this, any web page could POST to
  `127.0.0.1:8080` and empty the Trash (CSRF), or reach it by DNS rebinding. curl sends no `Origin`, so it passes.
  JSON bodies accept any Content-Type because `curl -d` sends form encoding.
- Error codes: `not_found` 404, `exists` 409, `no_space` 507, `invalid_name` / `invalid_path` / `into_itself` /
  `not_a_folder` / `is_a_folder` / `invalid` 400, `parent_trashed` / `not_empty` / `stale_scan` 409,
  `too_large` 413, `forbidden` 403, `internal` 500 (logged). Partial results ride along on errors
  (`paths`, `ids`, or `done/conflicts/skipped` for paste).
- Extra request fields: `POST /api/trash/restore {ids, parents}` (`parents:true` = "Restore the folder too?" yes);
  `POST /api/recover/scan {type, deep, showExisting}`; `GET /api/recover/types?deep=1&showExisting=1`;
  `GET /api/fs/list?path=&hidden=1`. `GET /api/recover/{scanId}/{id}/info` adds `reason` (emblem tooltip) and
  `note` (identical content shows once).
- Raw files: only png/jpeg/gif/webp/bmp/pdf/plain text/audio/video are inline; everything else (SVG, HTML
  included) is `application/octet-stream` + attachment. All raw responses carry nosniff + the sandbox CSP.
  Shortcut: `/api/fs/raw` dumps the whole file per request, also per video Range request.
- `--image .../lab.img` is refused. The state file is `<image without ext>-state.json` (`disk/web-state.json`).
  `disk/web-state.json` is untracked until Phase 7 adds it to `.gitignore` (`*.img` already covers `web.img`).
- `cmd/webapp/web/index.html` is a placeholder so `//go:embed web` builds; Phase 5 replaces it.
- Generation is in memory, so it restarts at 0 after a restart; scan ids are random, so old ids are just unknown
  (`stale_scan`).

## 10. Phase 5 decisions (frontend: Files window)

- **Layout** (`cmd/webapp/web/`): `index.html`, `css/style.css`, `icons/*.svg` (own line glyphs, drawn through CSS
  masks so they take `currentColor`, plus `folder.svg`), and ES modules: `app.js` (boot, routes, keyboard),
  `router.js` (hash routes + Back/Forward state), `state.js` (state, events, undo stack), `api.js`, `actions.js`
  (operations + all right-click menus), `clipboard.js` (the ONE `paste()`), `dnd.js`, `selection.js`,
  `views/files.js`, `ui/*`. `util.js` holds shared helpers. Every file is under 220 lines.
- **Paste runs one item per request** (`POST /api/fs/paste` per source), so big pastes get per-item progress in the
  pie and each conflict gets the Skip / Keep Both / Replace dialog with "Apply to all". Keys, menus, Move to… /
  Copy to… and every drop call this same function, so they share the dialog, progress, toast and Undo.
- **Undo** (Ctrl+Z and toast buttons): trash → restore (with parents); copy/upload/new item → permanent delete of the
  new copy; move → move back (and rename back if it was renamed on the way); rename → rename back. Undo of a
  Replace cannot bring back the replaced file (as in Nautilus).
- **Ctrl+V** is handled by the `paste` event (it also sees OS clipboard files: screenshots become
  `Pasted image YYYY-MM-DD HH-MM-SS.png`). A keydown fallback pastes the app clipboard if no `paste` event arrives
  within 150 ms (synthetic/automation key events send none).
- Ctrl+V with exactly one folder selected pastes into that folder (as the spec says), unless that folder is itself on
  the clipboard (then into the current folder).
- **Thumbnails**: png/jpeg/gif/webp/bmp use the raw URL with `&v=<inode>`; an image that cannot be decoded falls back
  to its type icon. Note: `disk/sample_files/vacation.jpg` is random bytes behind a JPEG header, so it never has a
  thumbnail; `diagram.png` is a real 8×8 PNG.
- **Placeholders**: Trash and Recover views are Phase 6; Recent, Starred, Network and Search are Phase 7. Their
  sidebar rows open a short placeholder; dropping onto sidebar Trash already works. Double-clicking a file opens its
  raw URL in a new tab until the Phase 7 viewer/editor/player exist.
- Not done: arrow-key navigation between items (not in 10.4), right-button drag (browsers do not start HTML5 drags
  with the right button), Ctrl+F (left to the browser until Phase 7 search).
- **How Phase 5 was checked**: the Claude in Chrome extension was not connected, so a separate Chrome was driven
  through the chrome-devtools MCP on a scratch image. Real key presses (Ctrl+A/C/X/V/Z/L/H/1/2, F2, Delete,
  Shift+Delete, Alt+Up/Home, Backspace, Esc), real clicks, a real file-picker upload and a real CDP drag of a
  3-item selection. Ctrl/Shift/Alt drags, desktop file drops, the OS image paste, Ctrl+click and the rubber band
  used synthetic DOM events, because the automation cannot hold modifiers during a drag or reach the OS clipboard.

## 11. RECOVERY_UX_PROMPT, phase R0: where the events come from

Checked 2026-12-04 against commit `ab269db`.

**Scanner passes (`internal/scanner/scanner.go`, `Run`)** and the events each one gives:

| stage | code | progress | found |
|---|---|---|---|
| `open` | superblock + group descriptors (`New`), then `recoverNames` | directory blocks read | – |
| `inodes` | first half of `passInodes`: every inode, collect deleted ones with an extent tree | inode-table blocks, per group | – |
| `extents` | second half of `passInodes`: `extract` each collected inode | the file's own extents | each file written |
| `journal` | `passJournal` → `journal.Scan` | journal blocks as they are read | each file written |
| `carve` (deep) | `passCarve` → `carver.Scan` | blocks read, through the `skip` callback | each file written |
| `verify` | after the passes: one event per result with SHA-256 and first bytes | – | – |
| `done` | end of `Run` | elapsed time | – |

- Today `passInodes` reads an inode and follows its extents in one loop. Splitting it into "collect, then follow"
  keeps the order of reads and writes per file, so the results stay the same.
- `carver.Scan` needs no change: it calls `skip(block)` for every block, so progress and cancel go through it.
- `journal` needs one optional hook (called for each journal block read).

**Extents.** `extract` has them (`dev.Extents(in)`), but `report.Result` only keeps `FirstBlk`. R1 adds
`Extents [][2]uint64` (`[start block, count]`). A carved file has no extents; it is assumed contiguous, so its range
is `[block, ceil(size / block size)]`.

**Group descriptors, bitmaps, journal inode (`internal/ext4`).**
- `GroupDescs` reads only the inode table start. The block bitmap (0x00, high 0x20), inode bitmap (0x04, high 0x24)
  and flags (0x12) are in the same 64-byte record. `BLOCK_UNINIT` (0x2) means the bitmap on disk is not valid and
  the group is free except for its metadata.
- The superblock struct needs `s_feature_ro_compat` (0x64, `sparse_super` = 0x1: which groups have a backup
  superblock) and `s_reserved_gdt_blocks` (0xCE).
- The journal is inode `SB.JournalInum` (8): `ReadInode` + `Extents`.
- `web.img` uses `flex_bg`: **the inode tables of all 4 groups sit in group 0** (blocks 73–2120) and the 16 MB journal
  is in group 2 (65536–69631). So the real disk map has one purple area at the start, not one per group as in
  `RecoverScan.dc.html`. The map shows the real layout.

## 12. RECOVERY_UX_PROMPT, phases R1–R5: decisions

- **Progress events are merged, not dropped.** At most 30 a second, but the block ranges of a skipped event travel
  with the next one, and one event closes each stage. The map can therefore light every square that was read.
- **Extra fields** (all additive): `scanner.FoundFile.CardBlock` (the block that held the inode record, or the journal
  block with the older copy) and `.Result`; `Event.ElapsedMs`; `evidence.cardBlock/cardCell/overwrittenBlocks/inUseBlocks`;
  `diskmap.image/blocksPerGroup`; the SSE `found` event has the display name, the dropdown type, `sha256` (the key it
  shares with `verify` and the item), `overwritten` and `hidden`; `verify` has `status`.
- **Where the mutex matters.** A deep scan holds the disk mutex, so nothing the live scan needs may wait for it:
  `vfs.Generation()` is atomic, the scan caches the disk layout before the engine starts, and `DiskMap` uses it.
  Other requests (folders, uploads) still wait for the scan.
- `vfs.WithSnapshot` replaces `Hashes`: the live hashes, the deleted log and the scan now come from one lock, so
  `found` events already know whether a file is really lost.
- **API change:** `POST /api/recover/scan` answers 202 `{scanId, cached}`; the items are at
  `GET /api/recover/scan/{id}/results?type=` (it waits for a running scan). The last recover step of the curl script in
  MASTER_PROMPT 14 needs that extra call.
- **A piece is one block.** The explainer says "pieces at blocks 9–13", so a 1 MB file has 254 pieces, not 1 (extents).
- **The map looks different from `RecoverScan.dc.html`**: with `flex_bg` all index cards are at the start of the disk.
  Legend entries were added for disk layout (superblock, bitmaps) and overwritten.
- **Back** from the results goes to the Recover home: "View results" replaces the scan screen in the history.
- **User change after R5:** `#recover` is the page with a box per file type again, not the
  explainer and dropdown of `RecoverHome.dc.html`. A box starts the live scan. The explainer moved to `#recover/how`,
  behind a "How it works" box and header button, so "Hide explainer" is gone. The sidebar always opens the boxes.
- **Scan screen restyled after R5** (asked for: vibrant, less boxed): one surface with the same photo, the progress bar
  split into the stages, each stage in the colour its squares have on the map, and the files as a strip of pictures. The
  "Now:" box and the green Done banner are gone: the sentence under the headline says what happens and then the outcome,
  and *View results* takes the place of the percentage. Map colours differ from the spec: used is teal, disk layout
  amber, overwritten red, and a square being read flashes white. With no files found the buttons are Deep Scan and
  Choose another type.
- **Home background:** `web/img/recover-bg.jpg` is the inside of a hard disk, "Free hard drive photo" from rawpixel
  (https://www.rawpixel.com/image/5906616/photo-image-public-domain-technology-free), CC0 1.0, mirrored. It replaces the
  drawn disk. The colour icons of the boxes, `web/icons/type-*.svg`, are our own drawings.
- The scan id, type and Deep Scan choice are in
  `sessionStorage`. After a server restart the old id is unknown, which also shows as "the disk changed".
- **Carving reads used space too** (engine behaviour, unchanged), so a deep scan can list parts of files that still
  exist as Unknown. Exact copies are hidden; for the others the panel says that the space is in use.
- **Journal pass:** `debugfs` never writes the journal, so on `web.img` it finds nothing. Finds in the journal
  (blue outline, "Index card found in the journal") were not seen with real data.
- **How it was checked:** Chrome on throwaway disks (port 8099), reduced motion with
  `--force-prefers-reduced-motion`, a 560 px window, and `player.js` in a small Node simulation (not in the repo).

## 13. DESKTOP_APP_PROMPT, phase D1: the window (Wails v3.1.0)

- **Layout.** `cmd/webapp/web` is now `frontend/`, and the HTTP handlers moved from `cmd/webapp` to `internal/httpapi`, so
  the desktop app and the developer web server share them. Both call the services in `internal/app`.
  `internal/desktop` has what only the desktop needs and no cgo, so its tests run without GTK. `cmd/files-recovery` is the
  window. The paths `cmd/webapp/web/…` in the older notes mean `frontend/…`.
- **No port.** The page is `wails://localhost/`. Its requests are answered in the process by `desktop.Server`. The page
  knows it is in the desktop because `location.protocol` is `wails:` (`js/desktop.js`).
- **Order at the start.** Wails checks for a running instance inside `application.New` and ends the second process there.
  Everything that touches the disk, `--reset` and the removal of old temp folders comes after it.
- **Native functions are requests too** (`/api/desktop/…`), not bound methods: one way to call Go, one error format, and they
  can be tested with `httptest`.
- **Files of the computer have an id.** The requests of the page name an id of a file that the user chose, dropped or
  pasted, never a path. This is a guard against mistakes, not a sandbox: the page can call the Wails runtime, which reports
  drops by path. What keeps strange code out of the page is the CSP.

What does not work in WebKitGTK 2.52 and what the app does instead (checked on mutter 50 and on X11):

| Problem | Instead |
|---|---|
| A form sent with `XMLHttpRequest` to `wails://` crashes the program in `webkit_uri_scheme_request_get_http_body` | `fetch`, which Wails repairs (no upload progress inside one file) |
| `<audio>` and `<video>` do not play from `wails://` | the file as a Blob (`viewer.js`) |
| The PDF viewer (PDF.js) does not run under the `sandbox` CSP of `/raw` | a Blob with the fixed type `application/pdf`. An HTML file renamed to `.pdf` stays a broken PDF. |
| The paste event has neither images nor files | Go reads the GTK clipboard (`gtk.c`) |
| Drag events have no Ctrl, Alt or Shift | Ctrl shows as `effectAllowed === 'copy'` (details in `dnd.js`), Alt counts if it is held when the drag starts. Pressing Alt later does nothing. |
| `dragover` comes only when the mouse moves, and `dragleave` has no `relatedTarget` | `dragenter` accepts a drop too; leaving is noticed by the element entered last |
| Wails ignores `Title` on a frameless window | `gtk_window_set_title` |
| `user-select` needs the prefix `-webkit-` | both are in the CSS |

- **Hostile files:** `evil.html` and `evil.svg` were opened in the viewer, in a frame, as the address of the window and
  renamed to `.pdf`. Nothing ran. The page also has a CSP that allows only the app's own files.
- **Window position:** a program cannot choose its position on Wayland, so only size and maximised state come back there.
- **App id:** `org.recoverylab.FilesRecovery` on Wayland, `files-recovery` as `WM_CLASS` on X11.

## 14. DESKTOP_APP_PROMPT, phase D2: native integration

- **Scan events go through a Wails stream, not through Wails events.** A stream belongs to one scan, keeps the order and ends
  when the page leaves. The payloads are those of the Server-Sent Events. `js/recover/events.js` hides the difference, so
  `player.js` did not change.
- **Save to Computer…** One file: save dialog in the download folder. Several files: folder dialog, and a taken name becomes
  `name (2).ext`. The file is written next to its place and then renamed, so a failed save never leaves half a file. The
  virtual disk and its `state.json` are refused, also through a link.
- **Open With Default App** gives `xdg-open` a read-only copy in the temp folder. Changes made there do not come back to the
  virtual disk, and the copy is gone after quitting.
- **Files from Nautilus** are taken by Wails' own GTK drop target (`EnableFileDrop`), which finds the element with
  `data-file-drop-target` under the mouse. It also marks elements while files are dragged inside the app, so the CSS ignores
  its class while `body.dragging` is set. Folders are skipped and the toast says so.
- **Quit with unsaved text:** the page tells Go when the editor changes. Closing the window is then cancelled and the page
  asks "Save changes?" first.
- **Notification:** sent when the scan ends, not when its animation ends, and only if the window has no focus. It counts the
  files with the same rule as the page. Clicking it brings the window back.
- **Temp folders carry the process id.** The single-instance check covers one login session only. The first version removed
  the temp folder of an instance that ran in another session; scans there failed until it was restarted.
- **Licence:** the repository has no licence file, so About says that none has been chosen yet.

## 15. DESKTOP_APP_PROMPT, phase D3: Storage and Source (`internal/storage`)

- **Differences from the sketch in section 6.** Calls take several items where the user can select several, so one action is
  one lock and one new generation. `Copy` and `Move` take trashed and host files too, because Paste does. `Star`, `Starred`,
  `Recent`, `Search`, `SaveText`, `OpenTrash`, `EmptyTrash` and `DeleteTrash` were added: the app has these functions. `Open`
  returns an `*os.File`, because video needs seeking.
- **Who uses what.** The services Files, Trash and Disk have only a `Storage`. Recover scans only a `Source`. The recovery
  engine also keeps its `*vfs.FS`: the deleted log, the hashes to compare with, and the lock that stops writes during a scan
  have no counterpart on a real disk, so an interface for them now would be a guess.
- **`ext4` and `recovery` changed a little**, although the plan says to keep them. `ext4.New` reads from an `io.ReaderAt`
  (`Open` uses it and works as before) and `recovery.New` takes the `Source`. Without that the engine would open the image by
  its path and `Source` would do nothing.
- **Tests for later versions:** `testStorage` and `testSource` in `storage_test.go` check any implementation. `RealHome` needs
  only a function that returns an empty one.
- **`--storage`** accepts `virtual` only. The list under "Disk to scan" comes from `GET /api/recover/sources`. The choice is
  not sent with the scan yet, because there is only one.

## 16. DESKTOP_APP_PROMPT, phase D4: packaging

- **`make deb`** runs `wails3 tool package` (nfpm inside) with `go run` at the version in `go.mod`, so nothing has to be
  installed and `go.mod` does not change. The configuration is `build/linux/nfpm.yaml`.
- **Dependencies** (changed in section 17) are the libraries that the program is linked to, and the programs
  it starts: `debugfs` and `mke2fs` (e2fsprogs) and `xdg-open` (xdg-utils).
- **`StartupWMClass`** is the Wayland app id. On X11 the class is `files-recovery`, the name of the `.desktop` file.
- **Removing** never touches home folders. `postremove.sh` prints where the virtual disk stays.
- **Maintainer** in the package is a placeholder, because the field is public. Set it before publishing the package. A licence
  is missing too.
- **No AppImage.** Wails can make one, but it downloads `linuxdeploy` from a moving "continuous" release and runs it, which
  goes against pinning versions. The result would still need `e2fsprogs` from the system.

## 17. One package for Ubuntu 22.04 and newer, and Linux Mint

The package of section 16 was built with GTK 4 and WebKitGTK 6.0. It could not be used everywhere:

| System | Problem |
|---|---|
| Ubuntu 22.04, Mint 21 | GTK 4.6 has no `gtk_file_dialog_*`, `gtk_css_provider_load_from_string` and `gdk_monitor_get_scale`, which Wails calls. glibc is 2.35, the program needed 2.38. |
| Ubuntu 24.04, Mint 22 | WebKitGTK 6.0 always starts its sandbox. 24.04 allows that only to programs with an AppArmor profile (`kernel.apparmor_restrict_unprivileged_userns`). Without one the program ends with "Failed to fully launch dbus-proxy". |

- **The package now uses GTK 3 and WebKitGTK 4.1** (`-tags gtk3` of Wails). Both exist from 22.04 to 26.04 and need no AppArmor
  profile. `make app` still uses GTK 4.
- **What that costs:** WebKitGTK 4.1 does not put the page into a sandbox unless the program asks, and Wails does not. User files
  are still kept from running by the CSP and by the viewer, which shows HTML and SVG as text.
- **Own code:** only the clipboard differs, `gtk3.c` next to `gtk.c`.
- **Build on 22.04.** On a newer system the C library replaces `strtol` with a version that 22.04 does not have. `make deb`
  checks this and stops.
- **App id:** with GTK 3 it is `files-recovery` on Wayland too, the name of the `.desktop` file.
