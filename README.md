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

## What's in the box

```
recovery-lab/
├── cmd/
│   ├── recover/         the recovery CLI
│   └── labsetup/        generates valid sample files (pure Go)
├── internal/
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
