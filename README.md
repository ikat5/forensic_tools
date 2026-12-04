# Recovery Lab

A **self-contained deleted-file recovery lab** for ext4, written in Go.

It ships with a one-command setup that builds a **100 MB virtual disk**, fills it
with real sample files (photo, video, pdf, docx, audio, source code, archive,
database), deletes some of them, and then lets you recover them by describing
what you lost in plain English:

```
"my photos"      -> recovers deleted images only
"pdf and docs"   -> recovers deleted documents only
"everything"     -> recovers every deleted file, sorted by type
```

Everything happens inside this folder. No real user data, no root required for
recovery, nothing touches your actual disks.

It also has **Files Recovery**, a desktop app that looks and works like Ubuntu's
file manager on its own ext4 virtual disk, with a Trash and a **Recover** page
built on the same engine: delete a file, then watch it come back
(see [Files Recovery — the desktop app](#files-recovery--the-desktop-app), with the
[installer](#install) for Ubuntu and Linux Mint).
The same user interface also runs in a browser, for development
(see [Files — the web app](#files--the-web-app)).

---

## Quick start

```bash
# 1. build the tools
make build            # or: go build -o recover ./cmd/recover

# 2. build the 100 MB virtual disk, fill it, delete a subset
make lab              # or: bash scripts/setup_lab.sh

# 3. recover
./recover --image disk/lab.img --want "my photos"
./recover --image disk/lab.img --want "pdf and documents"
./recover --image disk/lab.img --want everything --json recovered/evidence.json
```

Recovered files land in `recovered/<category>/`, and the originals stay in
`disk/sample_files/` so you can prove they came back byte-identical:

```bash
sha256sum disk/sample_files/vacation.jpg recovered/image/vacation.jpg
```

> Build note: use `go build ./cmd/...` (or `make build`), not `go build ./...`.
> The lab writes a realistic `server.go` sample into `disk/sample_files/`, and
> scoping the build keeps the toolchain from trying to compile that sample.

---

## Files Recovery — the desktop app

For **Ubuntu 22.04 or newer**, and what is based on it: Linux Mint 21 and newer,
Kubuntu, Xubuntu and so on (64-bit Intel or AMD). It has its own window, opens no
port and uses no network.

### Install

1. Download the installer:
   **[files-recovery_1.0.0_amd64.deb](https://github.com/ikat5/forensic_tools/releases/download/v1.0.0/files-recovery_1.0.0_amd64.deb)**
   (4.5 MB, all versions are under [Releases](https://github.com/ikat5/forensic_tools/releases)).
2. Open a terminal in the folder with the file and install it:

   ```bash
   cd ~/Downloads
   sudo apt update
   sudo apt install ./files-recovery_1.0.0_amd64.deb
   ```

3. Open the app menu, type **Files Recovery** and click it. In a terminal:
   `files-recovery`.

You need an internet connection for step 2: `apt` also installs what the app needs: GTK 3, WebKitGTK 4.1,
`e2fsprogs`, `xdg-utils` and the video codecs of `gstreamer1.0-libav`.

### Build it

You need Go 1.26+ ([go.dev/dl](https://go.dev/dl/) or `sudo snap install go --classic`) and these packages:

```bash
sudo apt install build-essential pkg-config libgtk-4-dev libwebkitgtk-6.0-dev e2fsprogs
make app        # bin/files-recovery, runs without installing
make launcher   # optional: adds bin/files-recovery to your own app grid, without the package
```

The package is built **on Ubuntu 22.04**, so that it starts there and on
everything newer. It uses GTK 3, because the GTK 4 build of `make app` does not
run on 22.04 and not reliably on 24.04 ([why](docs/NOTES.md)).

```bash
sudo apt install build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev e2fsprogs
make deb        # bin/files-recovery_1.0.0_amd64.deb
```

The first `make deb` downloads the packager of Wails. The entry of
`make launcher` hides the one of the package: delete
`~/.local/share/applications/files-recovery.desktop` before you install the package.

### Where your files are

The first start creates a **512 MB virtual disk**. Everything in the window
happens inside it, never on your own files.

| What | Where |
|---|---|
| Virtual disk and its state | `~/.local/share/files-recovery/` |
| Window size and view settings | `~/.config/files-recovery/settings.json` |

Files come in by drag and drop from Nautilus, Ctrl+V or *Upload Files…*, and go
out with *Save to Computer…*. *Reset Virtual Disk…* in the ≡ menu starts again
with an empty disk.

### Remove

```bash
sudo apt remove files-recovery
```

This keeps your virtual disk. Delete `~/.local/share/files-recovery` and
`~/.config/files-recovery` yourself if you do not need them any more.

[How to use it](#how-to-use-it) is the same as for the web app.

---

## Files — the web app

A copy of Ubuntu's Files app in the browser. It runs on a **real ext4 virtual
disk** (`disk/web.img`), has a Trash, and has a **Recover** page that brings
deleted files back with the recovery engine described further down.

### How to start it

You need Go 1.26+ and `debugfs` (Ubuntu/Debian: `sudo apt install e2fsprogs`).

```bash
make web        # builds ./webapp (same as: go build -o webapp ./cmd/webapp)
./webapp        # first start creates disk/web.img (512 MB) and its home folders
```

Open **http://127.0.0.1:8080**. Stop the server with Ctrl+C.

`make serve` builds and starts it in one step. Useful variants:

```bash
./webapp --reset --seed disk/sample_files   # fresh disk, sample files copied into the home folders
./webapp --addr 127.0.0.1:9000              # another port
./webapp --image /tmp/test.img              # another disk image (created if missing)
```

> `--reset` deletes `disk/web.img` and `disk/web-state.json` first: everything
> on the old disk is gone. Without it, the disk and its Trash are kept between runs.

All flags: `--image` (default `disk/web.img`), `--size` (MB, only when
creating), `--addr` (default `127.0.0.1:8080`), `--reset`, `--seed <folder>`,
`--max-upload` (MB per request). The lab disk `disk/lab.img` is never touched.

| | |
|---|---|
| ![A folder with four files selected](docs/screenshots/files.png) | ![Recover: a box for every file type](docs/screenshots/recover.png) |
| **Files**: grid and list views, Ctrl+C / Ctrl+X / Ctrl+V, drag and drop, Undo | **Recover**: click a file type to scan for it |
| ![The live scan with the disk map](docs/screenshots/recover-scan.png) | ![A damaged file and how it was recovered](docs/screenshots/recover-results.png) |
| **Live scan**: the real disk as squares, read in front of you | **Results**: where each file was on the disk and what proves it |
| ![A recovered PDF in the viewer](docs/screenshots/viewer.png) | ![Search results](docs/screenshots/search.png) |
| **Viewer**: images (←/→), PDF, audio/video player, text editor (Ctrl+S) | **Search** (Ctrl+F), **Recent** and **Starred** |
| ![Other Locations with the virtual disk](docs/screenshots/network.png) | ![The Trash](docs/screenshots/trash.png) |
| **Network**: the virtual disk and its free space | **Trash**: Restore, Delete Permanently, Empty |
| ![The animated explainer](docs/screenshots/recover-how.png) | |
| **How it works**: five short animations about deleted files | |

### How to use it

- **Files:** works like Nautilus. Click, Ctrl+click and Shift+click select;
  Ctrl+A selects all; Ctrl+C / Ctrl+X / Ctrl+V copy, cut and paste; F2 renames;
  Delete moves to the Trash; Shift+Delete deletes permanently; Ctrl+Z undoes.
  Drag files onto folders, the sidebar or the path bar (Ctrl = copy, Alt = ask).
  Drop files from your desktop to upload them. Double-click a file to open it
  in the viewer, player or text editor.
- **Trash:** Restore puts items back in their original folder. Empty deletes
  them from the disk; after that only Recover may bring them back.
- **Recover:** click the box of a file type and the scan starts. The *How it
  works* box explains in five short animations how a deleted file can come back.
  The live scan shows a map of the disk:
  index cards (inode tables) and the journal light up as they are read, and the
  squares of each deleted file turn orange when it is found. *Skip animation*
  jumps to the end, *Cancel* stops the scan.
- **Results:** select a file to see where its pieces were and five steps of
  evidence (index card, name, pieces, first bytes, fingerprint). Restore it from
  the panel or the right-click menu, or Ctrl+C here and Ctrl+V in any folder.
  *Replay the scan* plays the same scan again. After a restore the disk has
  changed, so the page asks you to scan again.

### How it works

```
browser (frontend/: plain ES modules, no build step)
   │  JSON over HTTP, 127.0.0.1 only
   ▼
cmd/webapp        the web server
internal/httpapi  HTTP API, security headers (shared with the desktop app)
internal/app      Files, Trash, Recover, Disk: what the user can do
   ├── internal/storage   the interfaces between the app and the disk; the virtual disk implements them
   ├── internal/vfs       folders, names, Trash, copy/cut/paste, Recent/Starred/Search, state file
   │      └── internal/disk   runs debugfs on disk/web.img (no mount, no root)
   └── internal/recovery  Recover: runs the scanner, sorts, names and checks what it finds
          └── internal/scanner, ext4, journal, carver   the recovery engine (below)
```

1. **The disk is a real ext4 image.** Every change (new folder, upload, paste,
   rename, delete) is a `debugfs` command on `disk/web.img`, so deleting a file
   really frees its inode and blocks, exactly as on a real disk.
2. **The Trash is a rename.** Move to Trash renames the item to a hidden
   `.trash-<id>` in place, so the data stays on the disk. Restore renames it back.
   Empty and Shift+Delete really delete it, and the app writes the name, path,
   time, inode and SHA-256 of each deleted file into a deletion log in
   `disk/web-state.json`.
3. **Every write bumps a generation number.** Recover keeps one scan per
   generation, for all file types. When the disk changes, the old scan is stale
   (409 `stale_scan`) and the page offers *Scan again*.
4. **A scan opens the image read-only** and runs the engine: the deleted-inode
   pass (inodes with a deletion time and no links, rebuilt from their extent
   trees), the jbd2 journal pass (older copies of inode-table blocks), and with
   Deep Scan the signature carver. The scan runs in the background and records
   every step (stages, block ranges read, files found, checks). The browser gets
   them as Server-Sent Events from `GET /api/recover/scan/<id>/events`, and
   `GET /api/recover/diskmap` says what each part of the disk holds. The live
   scan shows only this data. A scan often takes less than a second, so the
   page plays the events slower and says how long the real scan took.
5. **Each result is checked**, not just found. Its name comes from the deletion
   log (matched by inode), then from directory-entry slack, else a made-up name.
   Its status compares its SHA-256 with the log:
   - ✓ **Identical**: same SHA-256 as the file that was deleted;
   - ! **Damaged**: it was deleted, but its blocks were reused by newer files;
   - ? **Unknown**: no record of it (for example carved by Deep Scan).
   Only ✓ is a proven recovery. Files whose content still exists on the disk
   are hidden (right-click empty space › *Show Files That Still Exist*).
6. **Restore** copies the recovered bytes out of the scan folder and writes
   them back into the image: into the original folder (recreated if needed, and
   `name (recovered).ext` if the name is taken) or into the folder you choose.

What to know:

- **Every write can destroy deleted data.** ext4 reuses freed inodes and
  blocks, so uploading, pasting or restoring one file can make another deleted
  file disappear from Recover. Recover what you need first.
- With `--seed`, the sample files live in the home folders, so a deleted copy
  of one is hidden in Recover until *Show Files That Still Exist* is on.
- Uploaded files are served with `nosniff`, a sandbox CSP, and as downloads for
  anything but images, PDF, plain text, audio and video, so an uploaded `.html`
  or `.svg` never runs.
- The photo on the Recover page is public domain (CC0, from rawpixel). It is
  embedded in the binary, so the app still works offline.
- Temporary files (scan folders, uploads) live under the system temp folder
  and are removed afterwards.

Checks: `make vet test` (`go vet` and `go test -race`; the desktop app is included if its GTK packages are installed).

---

## What's in the box

```
recovery-lab/
├── cmd/
│   ├── recover/         the recovery CLI
│   ├── labsetup/        generates valid sample files (pure Go)
│   ├── files-recovery/  the desktop app: the Files user interface in its own window
│   └── webapp/          the Files web app (developer web server)
├── frontend/            the user interface: HTML, CSS, JS, icons (embedded in both)
├── internal/
│   ├── app/             what the user can do: Files, Trash, Recover, Disk
│   ├── httpapi/         the JSON API over app
│   ├── desktop/         desktop only: folders, settings, requests of the window
│   ├── disk/            debugfs wrapper for the virtual disk
│   ├── storage/         the Storage and Source interfaces, and the virtual disk behind them
│   ├── vfs/             folders, Trash, paste, Recent/Starred/Search
│   ├── recovery/        Recover: scans, types, status, restore
│   ├── ext4/            on-disk structures: superblock, inode, extent tree
│   ├── journal/         jbd2 journal parser + ghost-inode recovery
│   ├── carver/          raw magic-number carving (last resort)
│   ├── filetypes/       plain-English query parsing + type identification
│   ├── scanner/         orchestration: the three passes + filename recovery
│   └── report/          result records, summary table, JSON evidence log
├── scripts/
│   └── setup_lab.sh     builds the 100 MB disk and deletes a subset
├── disk/                the virtual disk + originals live here (created by setup)
├── Makefile
└── README.md
```

---

## How the recovery works — the full flow

When you run `./recover --image disk/lab.img --want "my photos"`, this happens:

### 1. The request becomes a filter

`filetypes.ParseQuery` reads your sentence, lowercases it, splits it into words,
and maps known words onto categories:

- `"photo" "photos" "image" "jpg" "png" ...` -> `image`
- `"pdf" "doc" "docx" "report" ...`          -> `document`
- `"video" "mp4" "movie" ...`                -> `video`
- `"everything" "all" "any"`                 -> no filter (recover all types)

So `"my photos"` becomes the filter `[image]`, and only images will be written
out. `"pdf and docs"` becomes `[document]`. `"recover all my deleted files"`
becomes the empty filter, meaning every type.

### 2. The filesystem is opened read-only

`ext4.Open` opens the image with `O_RDONLY` and parses the **superblock** (block
size, inode size, inodes per group, journal location). Forensic work must never
alter the evidence, so read-only is a hard rule.

### 3. Filenames are recovered first

`scanner.recoverNames` walks every directory on the disk and reads its entries,
then re-scans the **slack space** after each entry. When a file is deleted, ext4
does not erase its directory entry — it just enlarges the previous entry's
`rec_len` to skip over it. The old name is still sitting there, and this pass
finds it. That is how a recovered file comes back as `vacation.jpg` instead of
`inode_20.jpg`.

### 4. Three recovery passes run, most reliable first

**Pass A — deleted-inode** (`scanner.passInodes`)
Scans every inode. A deleted file has the signature `i_dtime != 0` **and**
`i_links_count == 0`. If the inode's **extent tree** is still intact, the file is
rebuilt from it directly: walk the extents (`ext4.Extents`, recursive for large
scattered files), read those disk blocks, glue them back together, and trim the
partly-used final block (`ext4.ReadFileData`). This is the cleanest recovery and
gives byte-identical results.

**Pass B — journal-ghost** (`scanner.passJournal`)
Sometimes ext4 wipes the extent pointers out of the live inode on delete. But
the ext4 **journal** (jbd2) keeps recent copies of metadata blocks it was about
to change — including older, still-intact copies of that inode-table block. This
pass reads the journal (which is **big-endian**, unlike ext4), finds historical
copies of inode-table blocks, and resurrects the intact extent tree from
history. It is the "ghost map" that survives a normal delete.

**Pass C — signature-carve** (`carver.Scan`)
The last resort, used when both the inode and the journal are gone. It scans the
raw disk block by block looking for **magic numbers** — `FF D8 FF` for JPEG,
`%PDF-` for PDF, `ftyp` for MP4, and so on — and carves the file out from there,
stopping at the format's footer when it has one (`FF D9` for JPEG, `%%EOF` for
PDF). It needs no filesystem metadata at all. Blocks already recovered by passes
A and B are skipped, so the same data is never reported twice.

### 5. Files are typed, de-duplicated, and written

For each recovered blob, `filetypes.Identify` names the format from its magic
bytes (or, for source code, from its content, since code has no magic number).
If a filename was recovered in step 3, its real extension corrects the type —
important because ZIP and DOCX share the same magic. The filter from step 1 is
applied, identical content is dropped by SHA-256, and the survivors are written
to `recovered/<category>/`, with a summary table and an optional JSON evidence
log.

---

## The "API" — how the packages fit together

Think of it as a pipeline. Each package does one job and hands off to the next.

```
                 your sentence ("my photos")
                            │
             filetypes.ParseQuery ─────────────► []Category filter
                            │
                     ext4.Open(image) ─────────► *Device (read-only)
                            │
      ┌─────────────────────┼─────────────────────────┐
      ▼                     ▼                          ▼
scanner.passInodes   scanner.passJournal        carver.Scan
 (Pass A)             (Pass B)                    (Pass C)
      │                     │                          │
      │  ext4.Extents       │ journal.RecoverInodes    │ filetypes.Identify
      │  ext4.ReadFileData  │ (jbd2, big-endian)       │ (magic numbers)
      └─────────────────────┴──────────┬───────────────┘
                                        ▼
                          filetypes.Identify + filter
                                        │
                                 SHA-256 de-dup
                                        │
                            recovered/<category>/name
                                        │
                        report.Print + report.WriteJSON
```

### Key functions you can reuse

| package | function | what it does |
|---|---|---|
| `filetypes` | `ParseQuery(string) []Category` | plain words → categories |
| `filetypes` | `Identify([]byte) Match` | bytes → format + category |
| `ext4` | `Open(path) (*Device, error)` | read-only ext4 reader |
| `ext4` | `(*Device) ReadInode(num, gds)` | load one inode |
| `ext4` | `(*Device) Extents(*Inode)` | walk the extent tree (recursive) |
| `ext4` | `(*Device) ReadFileData(exts, size)` | rebuild file bytes |
| `journal` | `Open(dev, gds) (*Journal, error)` | open the jbd2 journal |
| `journal` | `(*Journal) RecoverInodes(...)` | resurrect ghost inodes |
| `carver` | `Scan(dev, filter, skip, found)` | magic-number carving |
| `scanner` | `New(dev, opts).Run()` | run all passes, return results |

---

## CLI reference

```
recover --image <path> [--want "words"] [flags]

--image       ext4 image or block device (required, opened read-only)
--want        what to recover, in plain words; omit to be asked interactively
--out         output directory (default "recovered")
--no-inode    skip the deleted-inode pass
--no-journal  skip the journal (ghost) pass
--no-carve    skip the signature-carve pass
--max-carve   stop carving after N files (0 = unlimited)
--json        also write a JSON evidence log to this path
--quiet       print only the final summary
```

---

## Using it on a real disk (outside the lab)

Always work from a copy, never the original disk:

```bash
sudo dd if=/dev/sdX of=evidence.img bs=4M status=progress
./recover --image evidence.img --want "my photos and pdfs"
```

The tool opens the target read-only regardless, but imaging first is correct
forensic practice.

---

## Limitations (honest list)

- **ext4 only.** No ext3 legacy block maps, no XFS/Btrfs/NTFS.
- **Carving assumes contiguous files.** A fragmented carved file may come back
  truncated; the inode and journal passes do not have this problem.
- **The journal is small and circular**, so ghost copies survive for hours to
  days depending on write activity.
- **Default `data=ordered` journaling stores only metadata**, not file contents,
  so the journal gives you the *map* — the data blocks must still be intact.
- Overwritten blocks are gone. The sooner you stop writing after a deletion, the
  better the odds.

---

## Verified

Every recovery path was tested against the generated 100 MB ext4 lab disk. All
seven deleted files came back **byte-identical (SHA-256)** to their originals
through the deleted-inode pass, with their real filenames restored from
directory slack, and the journal-ghost path was verified separately by wiping a
live inode's pointers before recovery.
