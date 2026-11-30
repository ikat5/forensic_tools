# Plan: Web frontend for recovery-lab (upload → delete → recover)

## Context
recovery-lab today is CLI only: `make lab` builds an ext4 image, `./recover` pulls deleted files back
(verified: 7/7 byte-identical via Pass A). Goal: a browser app where a person uploads any file,
deletes it, then clicks **Recover** and gets it back — using the real recovery engine, not a trash bin.

Decisions (from user):
- Frontend: plain HTML/JS/CSS, embedded in the Go binary (`//go:embed`), no Node.
- Storage: files live **inside an ext4 image**. Upload/delete go through `debugfs` (no root, no mount).
  Recover runs the existing `scanner` on the image and writes the file back.

## Architecture
```
browser (index.html + app.js)
   │  fetch /api/...
cmd/webapp (net/http, Go 1.22 pattern routing, one sync.Mutex around ALL disk ops)
   ├─ internal/disk      debugfs wrapper: Create, Write, Remove, List, Dump
   └─ internal/scanner   existing: scanner.New(dev, Options{DoInode, DoJournal}).Run()
          └─ ext4.Open (read-only)
disk/web.img  (separate from disk/lab.img; created on first start)
disk/web-index.json  (upload-time SHA-256 per name + restored inode list)
```

## Reuse (do not rewrite)
- `ext4.Open` — `internal/ext4/ext4.go:49`
- `scanner.New` / `Run` / `Options` — `internal/scanner/scanner.go:29-100`. Returns `[]report.Result`
  with `Inode`, `Name` (from dir slack), `SHA256`, `Size`, `Format`, `Category`, `Method`, `OutPath`.
- `report.Result` JSON tags — `internal/report/report.go:25`; send it straight to the browser.
- Unknown file types already work: `Identify` falls back to `unknown/.bin` and the nil filter passes
  everything (`filetypes.go:174,228`), so "all kinds of file" needs no engine change.
- Image flags from `scripts/setup_lab.sh`: `mke2fs -t ext4 -F -b 4096 -I 256 <img> <N>m`.

## New files
| file | job |
|---|---|
| `internal/disk/disk.go` | `exec.Command("debugfs", ...)` wrapper. `Create(img, sizeMB)`, `Write(img, hostPath, name)`, `Remove(img, name)`, `List(img) ([]Entry, error)` via `ls -p` (`/ino/mode/uid/gid/name/size/`; keep mode `100xxx`, skip `lost+found`), `Dump(img, name, hostPath)`. debugfs exits 0 on many errors, so also check stderr. |
| `internal/disk/disk_test.go` | round trip: create img → write → remove → scanner Run → SHA equals original. `t.Skip` if `debugfs` missing. |
| `cmd/webapp/main.go` | flags `--image disk/web.img --size 512 --addr 127.0.0.1:8080`; create image if missing; routes; embed `web/`. |
| `cmd/webapp/handlers.go` | API handlers below. |
| `cmd/webapp/handlers_test.go` | `httptest`: upload → list → delete → deleted list → recover → download, compare bytes. |
| `cmd/webapp/web/index.html`, `app.js`, `style.css` | UI. |
| `Makefile`, `.gitignore`, `README.md` | add `web:` (`go build -o webapp ./cmd/webapp`) and `serve:`; ignore `/webapp`, `disk/web-index.json`; short README section. |

## API
| method + path | does |
|---|---|
| `GET /api/files` | live files from `disk.List` |
| `POST /api/files` (multipart `file`) | validate name, save to temp file, `disk.Write`, store SHA in index. 409 if name exists. |
| `GET /api/files/{name}` | `disk.Dump` to temp, stream download |
| `DELETE /api/files/{name}` | `disk.Remove` |
| `GET /api/deleted` | `ext4.Open` + scanner (`DoInode`,`DoJournal`, no carve, `Verbose:false`, `OutDir`=temp dir, removed after). Drop inodes in index's restored list. Add `identical: sha == index[name]`. |
| `POST /api/deleted/{inode}/recover` | rescan, find result by inode, `disk.Write` its `OutPath` back under original name (`name_restored.ext` if taken), mark inode restored. Return `{name, sha256, identical}`. |
| `GET /api/deleted/{inode}/download` | rescan, stream recovered bytes without writing back |
| `POST /api/scan/deep` (phase 4) | same scan with `DoCarve:true`; carved files download-only |

## UI (single page)
- Upload box (drag-drop + file input, multiple files) via `fetch` + `FormData`.
- **Files** table: name, size, Download, Delete (confirm in-page, not `alert`).
- **Deleted** table: name (or `inode_N`), size, format, method, Recover, Download; badge
  "byte-identical" / "changed or overwritten" from `identical`.
- After each action refetch both tables. Show errors from JSON `{error}` body.

## Rules that must hold
- **Security:** bind `127.0.0.1` by default. Filename whitelist `^[A-Za-z0-9._-]{1,200}$`
  (debugfs `-R` takes one command string, so spaces/quotes would break it or inject commands).
  `http.MaxBytesReader` upload cap (default 200 MB, below image size). Never use a shell.
- Temp files under `os.TempDir()`, not the project dir: project path has a space
  (`forensic tools`) and the temp path goes inside the debugfs `-R` string.
- One `sync.Mutex` for every debugfs call and scanner run (reading ext4 mid-write = torn reads).
- Never touch `disk/lab.img`; the CLI lab stays as is.
- Honest UX: new uploads can reuse a deleted file's blocks, then recovery gives wrong bytes or nothing.
  Show `identical:false` instead of claiming success.
- Known engine limit: scanner de-dups by SHA, so two deleted files with identical content show as one.

## Build order (one Claude session per phase; each ends green)
0. **Copy this plan into the repo** as `docs/webapp-plan.md`, so every new Claude session can read it
   (this file lives in `~/.claude/plans/`, outside the project). Start each phase prompt with
   "Follow `docs/webapp-plan.md`, phase N."
1. **disk package** — prompt: "Create `internal/disk` wrapping debugfs per the plan, plus a
   round-trip test using `scanner`." Check: `go test ./internal/disk/`.
2. **API** — prompt: "Create `cmd/webapp` with the API table, mutex, validation, index file,
   httptest test." Check: `go test ./cmd/webapp/` and the curl run below.
3. **Frontend** — prompt: "Create `cmd/webapp/web/` single page per the UI section, embedded with
   `//go:embed`." Check: full flow in browser.
4. **Extras** — deep-scan button, Makefile/.gitignore/README.

## Verification
```bash
go vet ./cmd/... ./internal/...
go test ./cmd/... ./internal/...
make web && ./webapp --image disk/web.img
# second terminal
curl -F file=@disk/sample_files/vacation.jpg localhost:8080/api/files
curl -X DELETE localhost:8080/api/files/vacation.jpg
curl localhost:8080/api/deleted                          # shows inode + name vacation.jpg
curl -X POST localhost:8080/api/deleted/<inode>/recover  # identical:true
curl -o back.jpg localhost:8080/api/files/vacation.jpg
sha256sum disk/sample_files/vacation.jpg back.jpg        # must match
```
Browser at `http://127.0.0.1:8080`: upload jpg, pdf, zip and a random `.bin`; delete all; recover
each; download and compare hashes. Overwrite test: delete → upload a big file → recover the old one
→ UI must show "changed or overwritten", not success.
