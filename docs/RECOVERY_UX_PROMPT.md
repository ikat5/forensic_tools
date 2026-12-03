# MASTER PROMPT — Recovery that people can understand
### recovery-lab Files · Recover page: animated "How recovery works", a live disk-map scan, and proof for every file

> **How to use this file**
> 1. Save it as `docs/RECOVERY_UX_PROMPT.md`. Unzip `recovery-design.zip` into `docs/design/recovery/`. It holds `RecoverHome.dc.html`, `RecoverScan.dc.html`, `RecoverResults.dc.html` and `current-scan-screen.png` (today's screen, which is being replaced).
> 2. This file **replaces section 9.3 of `docs/MASTER_PROMPT.md`** and the current scanning screen. Everything else in `MASTER_PROMPT.md` still applies.
> 3. One Claude Code session per phase (section 9). Start each with:
>    *"Read `docs/MASTER_PROMPT.md`, then `docs/RECOVERY_UX_PROMPT.md`, and look at `docs/design/recovery/`. Do **Phase RN** only. Stop when its checks pass and show me."*

---

## 1. The problem

Today's scan screen (`current-scan-screen.png`) shows a spinning hard-disk picture, a progress bar and a technical log ("Reading the jbd2 journal (inode 8)…"). Someone who doesn't know about disks can't tell:
- why a deleted file can come back at all,
- what the app is doing while it scans,
- where a recovered file came from, or why one comes back whole and another damaged.

It feels like the files are fetched from a database, not recovered from the disk.

## 2. The goal: three screens

| screen | design file | job |
|---|---|---|
| **R1 Recover home** | `RecoverHome.dc.html` | An **animated 5-step explainer**, "How recovery works", plus a **Start a recovery** card (type dropdown, Deep scan, **Scan the disk**). |
| **R2 Live scan** | `RecoverScan.dc.html` | A **disk map**: the virtual disk drawn as squares, coloured by what is on it, with the scanner visibly reading it. Stage stepper, "Now:" explanation, found files sliding in, counters, Done banner. |
| **R3 Results** | `RecoverResults.dc.html` | The recovered files grid (as before) plus a **"How this file was recovered"** panel: where its pieces were on the disk, a 5-step evidence timeline, and Restore/Copy/Download. |

The spinning-disk picture is removed. The current log lines move into a collapsible **"Technical log"** at the bottom of R2.

## 3. Rules for honest animation

1. **R2 and R3 show only real data.** Every square's colour comes from the real disk layout. Every orange square comes from a real deleted file's real block ranges, and every file in the list comes from a real scan event. Nothing is invented.
2. **Only the pace may be slowed down.** The real scan takes under a second. The UI plays the recorded events at a readable pace and then says so: *"The real scan took 0.8 s; the animation was slowed down so you can follow it."* **Skip animation** jumps straight to the end.
3. **R1 is a teaching animation** with one fixed example file (`cat.jpg`, blocks 9–13). It is the only place with made-up data, and it is clearly an example.
4. Words are for people with no technical knowledge: *index cards* (inode tables), *pieces* (blocks/extents), *the disk's diary* (journal), *fingerprint* (SHA-256). Real terms live only under **"Technical details"** and in the Technical log.
5. `prefers-reduced-motion`: no sweeping or flying. The explainer shows each scene's final frame with Prev/Next. The map updates without effects.

---

## 4. Backend

### 4.1 Progress events from the scanner (small, additive engine change)
Read `internal/scanner/scanner.go` first, and find where each pass runs (inode tables, extents, journal, carving).

- Add **`Progress func(Event)`** to `scanner.Options`. When it is `nil`, nothing changes; the CLI and the existing tests must stay identical.
- `Event`:
  ```go
  type Event struct {
      Stage   string     // "open","inodes","extents","journal","carve","verify","done"
      Kind    string     // "stage","progress","found","verify","done"
      Done, Total uint64 // progress inside the stage (inodes checked, journal blocks, carve blocks…)
      Group   int        // block group being read, -1 if none
      Blocks  [][2]uint64 // [startBlock, count] ranges being read right now (for the "being read" outline)
      Found   *FoundFile // for Kind "found"
      Verify  *VerifyInfo
      Message string     // the technical log line (keep today's log wording)
  }
  type FoundFile  struct { Inode uint32; Group int; FoundIn string /*"inode-table"|"journal"|"carving"*/; Extents [][2]uint64; Name string; Type string; Size uint64 }
  type VerifyInfo struct { Inode uint32; SHA256 string; FirstBytes string /*hex, 8 bytes*/; Type string }
  ```
- Emit: one `stage` event at the start of each pass; `progress` events **at most 30/s** (inodes per group, journal blocks, carve offset); **every** `found` and `verify` event (never throttled); one final `done` with the elapsed time.
- If `report.Result` has no extents today, add `Extents [][2]uint64 \`json:"extents,omitempty"\`` (additive).
- Test: `Run()` returns identical results with and without `Progress`, and `found` events match the results 1:1.

### 4.2 Disk map
`GET /api/recover/diskmap?cells=576` →
```json
{ "generation": 12, "totalBlocks": 131072, "blockSize": 4096, "blocksPerCell": 228,
  "groups": [ {"firstCell":0,"lastCell":143}, … ],
  "cells": "MMIIIIIIIIUUFFUF…"  }
```
- One letter per cell: `M` metadata (superblock, group descriptors, bitmaps), `I` inode table, `J` journal (inode 8's extents), `U` in use, `F` free.
- Build it with `internal/ext4` (read-only): superblock, group descriptors (block bitmap, inode bitmap, inode table start + length), the journal inode's extents, and the block bitmaps.
- A cell covers `blocksPerCell` blocks. Its letter: if any block is M/I/J, use that (priority M > I > J); otherwise `U` if at least half its blocks are in use, else `F`.
- A block maps to cell `floor(block / blocksPerCell)`. The frontend uses the same rule for found extents.
- Cache it per generation. Hold the disk mutex while reading.

### 4.3 Streaming scan
| method + path | does |
|---|---|
| `POST /api/recover/scan` `{type, deep}` | returns `{scanId}` at once (202) and runs the scan in a goroutine **holding the disk mutex**. The scan always covers **all types**, so later type switches are instant; `type` only sets what the UI highlights. If a finished scan exists for (generation, deep), return its id. |
| `GET /api/recover/scan/{id}/events` | **Server-Sent Events** (`text/event-stream`): `event: stage|progress|found|verify|done|error`, `data: <JSON>`, flush after each, a `: ping` comment every 15 s. Every scan **records its events**, so a late subscriber or **Replay the scan** gets the full sequence from the start. |
| `POST /api/recover/scan/{id}/cancel` | cancels through a `context.Context` passed into the scanner (check it between groups / every N blocks). |
| `GET /api/recover/scan/{id}/results?type=image` | the items (shape below), filtered by type |

### 4.4 Evidence on every item
Add to the item from `MASTER_PROMPT.md` section 7:
```json
"evidence": {
  "foundIn": "inode-table|journal|carving",
  "inode": 5131, "group": 1, "deletedAt": "RFC3339|null",
  "nameFrom": "delete-log|dir-entry|generated", "originalPath": "/Pictures/Holiday 2026",
  "extents": [[33800, 590]], "cells": [148,149,150,151,152],
  "firstBytes": "FFD8FFE0", "detectedType": "JPEG",
  "sha256": "…", "uploadSha256": "…|null",
  "status": "identical|damaged|unknown",
  "overwrittenCells": [149]
}
```
`overwrittenCells` = cells whose blocks from this file's extents are **now allocated** in the block bitmap (taken by a newer file). This explains a **Damaged** status visually.

---

## 5. Frontend

All new code goes under `cmd/webapp/web/js/recover/`: `home.js`, `explainer.js`, `scan.js`, `diskmap.js` (one shared renderer), `player.js` (event pacing), `results.js`, `strings.js` (every user-facing sentence lives here). Styles go in `css/recover.css`. Plain ES modules, no libraries.

### 5.1 R1 — Recover home (`#recover`)
- The sidebar **Recover** entry opens R1 when no scan is selected. A **How it works** button in the headerbar of every Recover screen opens R1.
- **Explainer card** (as in the design): a stage area (≈ 600×280, dark) on the left, the 5-step list on the right (number dot, title, one-line subtitle; the current step has a filling progress bar), the caption under the stage, then a **Technical details** `<details>`, then ‹ Pause/Play ›.
- It autoplays: each scene lasts **5.2 s**, then the next, looping. Clicking a step jumps there and restarts the timer. The caption is also the stage's `aria-label`.
- **Scenes** (DOM + CSS keyframes only: no canvas, video or GIF; copy the texts exactly from `RecoverHome.dc.html` into `strings.js`):
  1. **You delete a file:** `cat.jpg` flies from the Pictures folder into the Trash; the Trash wiggles; "Empty Trash" appears.
  2. **Only the name is erased:** a "Pictures folder — list of names" card; the `cat.jpg → blocks 9–13` line is struck through and fades. Under it, a 24-block disk strip in which cat's 5 orange blocks turn **striped** (free but still there), with the label *"cat.jpg's bytes are still here, only marked as free space."*
  3. **The scanner reads the disk:** a row of 8 index cards in which `#5127` glows, then *"Deleted card #5127: cat.jpg, pieces at blocks 9–13."* A white **read head** slides across the 24-block strip, and each striped orange block lights up as the head passes it.
  4. **Pieces are put back together:** 5 orange blocks fly in from scattered places (CSS vars `--x --y --r`) and stack in order; "cat.jpg rebuilt" pops in.
  5. **Checked and restored:** two fingerprint lines with the same value and a **✓ Identical** pill; the file flies into the Pictures folder; an amber note with one block turning grey: *"Recover early: a new file can be written over free blocks…"*
- **Start a recovery card:** a `<select>` (All Files, Images, PDFs, Documents, Spreadsheets, Presentations, Archives, Audio, Video, Other), a Deep scan checkbox, the primary button **Scan the disk**, and the line *"Scanning only reads the disk. Nothing changes until you restore a file."*
- On first visit the explainer is expanded. A **Hide explainer** link collapses it to one line ("How recovery works ▸"); remember that in `localStorage` (try/catch).

### 5.2 R2 — Live scan (`#recover/scan/<id>`)
Layout as in `RecoverScan.dc.html`, top to bottom:
1. Headline (**"Reading the disk for deleted images"**, then **"Scan finished"**), the line *"web.img · 512 MB · 131,072 blocks of 4 KB · opened read-only, nothing is changed"*, and a big %.
2. Progress bar. Weights: open 2 %, index cards 40 %, pieces 20 %, journal 18 %, verify 20 % (when deep: carving 25 %, others scaled down).
3. **Stage stepper:** Open the disk · Read index cards · Follow the pieces · Check the journal · (Carve free space, only for deep scans) · Verify. Done stages show ✓ green, the current one an orange pulsing dot and outline, later ones grey.
4. **"Now:" box** (`aria-live="polite"`) with the plain sentence for the current stage (texts in the design).
5. **Disk map card** (left, wide):
   - Draw it on a `<canvas>`, devicePixelRatio aware, resized with `ResizeObserver`. Columns = `floor(width / 14)`, rows chosen so the total ≈ 576 cells; request `/diskmap?cells=<n>`. Group labels on the left; legend below.
   - Colours: index cards `#4a3680` → lit `#8b5cf6` once read; journal `#1d4a85` → lit `#3b8cf0`; in use `#55555e`; free `#2c2c31`; **deleted file of the chosen type `#E95420`** (glow when it first appears); deleted files of other types `#6b3a24`; overwritten `#8a8a96`; being read now: a white 2 px outline.
   - Drive it **only** from events: `progress.Blocks` → outline those cells for 300 ms; `stage inodes` + `Group` → light that group's inode cells; `found.Extents` → paint those cells orange/brown; `journal` progress → light journal cells.
   - Give it `role="img"` and an `aria-label` that updates (*"Disk map of web.img. 7 deleted images found so far."*). Hovering a cell shows a tooltip: *"Blocks 33,744–33,971 · free · part of vacation.jpg (deleted)"*.
6. **Found so far** card (right): three counters (index cards checked, blocks read, deleted <type> found) and a list where each found file slides in (thumbnail or type icon, name, *"card #5131 · 5 pieces · found in inode table"*), its badge going from **Checking…** to **✓ Identical** / **! Damaged** / **? Unknown** on its `verify` event. Newest on top.
7. **Done banner** (green): *"Done: 9 deleted images found and rebuilt."*, the real time + the slowed-down note, and **View results** (primary).
8. **Technical log** `<details>`, closed by default: the `Message` lines (today's log, monospace).
- **Header buttons:** **Skip animation** (flush the player to the end), **Cancel** (POST cancel, back to R1).
- **`player.js`** (the event pacer): queue the SSE events and play them with a minimum of **1.5 s per stage**, **350 ms per found item**, **250 ms per verify**; batch progress events into frames (rAF). Cap the slowed-down total at **12 s**. If the real scan is slower than the animation, simply show it live. A replay (cached scan) uses the same player.

### 5.3 R3 — Results (`#recover/image`)
- Same grid and type dropdown as before. The bar adds *"9 recovered · disk scanned in 0.8 s"* and a **Replay the scan** link (opens R2 for the same scan id and replays).
- Selecting a file fills the right panel **"How this file was recovered"** (`RecoverResults.dc.html`):
  - Thumbnail, name, status pill, and a one-sentence summary (*"Found whole. Every piece was still on the disk and the fingerprint matches."* / *"Found, but one of its pieces now belongs to a newer file…"*).
  - **Where it was on the disk:** a small disk map (same renderer). This file's `cells` blink orange, `overwrittenCells` are grey, its index card's cell has a violet outline (blue if it was found in the journal), and everything else is dimmed. Caption: *"Bright squares: its 5 pieces in group 1, all still marked free and untouched. Outlined: the index card that pointed to them."*
  - **How it was recovered**, a 5-step timeline built from `evidence`:
    1. Deleted index card found (or "Index card found in the journal", or "Found by carving: matched the file's start signature").
    2. Name and folder (and where the name came from).
    3. Pieces followed (count, size, block range).
    4. File type checked (first bytes + type).
    5. Fingerprint matches (green) / does not match (amber, with the overwritten explanation) / no fingerprint on record (grey).
  - Buttons: **Restore to <original folder>**, **Copy**, **Download**.

### 5.4 Shared
- The type dropdown on R1 and R3 sets the highlighted type; switching it on R3 refilters with no new scan.
- After a restore, the generation changes. The next visit to R3 asks for a new scan ("The disk changed since the last scan. **Scan again**") instead of showing stale data.
- The Recover screens use the window, sidebar, colours and fonts from `MASTER_PROMPT.md` section 9.1.

---

## 6. Accessibility
- All controls are real `<button>`, `<select>` and `<a>` elements; focus rings are visible; ‹ › Pause work from the keyboard (←/→/Space while the explainer has focus).
- `aria-live="polite"` for stage changes and the Done banner; don't announce every progress tick.
- Text contrast ≥ 4.5:1 (use `#C2410C` behind white text). Map colours differ in lightness, not only hue.
- Reduced motion: section 3, rule 5.

## 7. Files touched
```
internal/scanner/scanner.go          + Progress, Event, ctx cancel (additive)
internal/report/report.go            + Extents (additive, if missing)
internal/recovery/diskmap.go         new: cells from ext4 layout
internal/recovery/events.go          new: recorder + fan-out for SSE
internal/recovery/evidence.go        new: evidence + overwrittenCells
cmd/webapp/handlers_recover.go       new routes (4.2, 4.3)
cmd/webapp/web/js/recover/*.js       new (5)
cmd/webapp/web/css/recover.css       new
cmd/webapp/web/...                   remove the old disk-platter scan view
```

## 8. Do not
- Do not fake events, squares or found files, and do not loop the R2 animation in the real app (the design file loops only so the mockup keeps playing).
- Do not use the disk-platter illustration, GIFs, videos or external animation libraries.
- Do not block the HTTP handler while scanning; use the goroutine + SSE.
- Do not change recovery results or CLI output.

---

## 9. Phases (one Claude Code session each; each ends green)

**R0 — Read and plan.** Read the scanner passes and `internal/ext4`. Write to `docs/NOTES.md` where each event will be emitted, how group descriptors, bitmaps and the journal inode are read, and whether extents are available. *Check:* notes exist; `go build ./...`.

**R1 — Engine events.** `Progress`, `Event`, ctx cancel, `Extents`. Tests: results identical with/without Progress; found events = results; cancel stops early. *Check:* `go test ./internal/scanner/ ./internal/report/ -race -v` and the CLI still passes Pass A.

**R2 — Disk map + evidence.** `diskmap.go` (+ test: on a fresh image, the first cells are M/I, the journal cells are J, and a 1 MB upload turns its cells to U), `evidence.go` (+ test: delete a file, upload a big file over its blocks → `overwrittenCells` is not empty and status = damaged). *Check:* `go test ./internal/recovery/ -v`.

**R3 — Streaming API.** The routes in 4.3, the event recorder, replay, cancel. `httptest` test: start a scan → read the SSE stream → see stage/found/verify/done in order; a second subscriber gets the same sequence. *Check:* `go test ./cmd/webapp/ -v` and `curl -N localhost:8080/api/recover/scan/<id>/events`.

**R4 — R1 screen.** The Recover home + explainer (all 5 scenes, autoplay, step list, pause, prev/next, Technical details, reduced motion) + the Start card. *Check:* compare side by side with `RecoverHome.dc.html`; checklist 1–3.

**R5 — R2 + R3 screens.** `diskmap.js` canvas renderer, `player.js`, the live scan screen, the results evidence panel, Replay, Skip, Cancel, stale-scan handling; remove the old platter screen. *Check:* compare with `RecoverScan.dc.html` and `RecoverResults.dc.html`; checklist 4–12.

---

## 10. Verification checklist
1. Open **Recover**: the explainer plays by itself; all 5 scenes animate; captions match the scenes; Pause/Prev/Next and clicking a step work.
2. **Technical details** opens and shows the real terms. Hide explainer is remembered after reload.
3. With OS "reduce motion" on: no movement; each scene shows its end state.
4. Upload 5 images, a pdf and a docx → trash → Empty Trash. Recover → Images → **Scan the disk**.
5. The disk map appears with purple index-card areas, a blue journal, grey used and dark free squares; the stepper advances; the "Now:" sentence changes per stage.
6. Orange squares appear exactly where the deleted images were (hover tooltip names the file); the pdf/docx show as brown "other deleted" squares.
7. Found files slide in; badges turn ✓ on verify; the Done banner shows the **real** elapsed time and the slowed-down note.
8. **Skip animation** jumps to the end immediately. **Cancel** during a deep scan stops it.
9. **View results** → select an image → its pieces blink on the mini map; the timeline shows card #, name source, pieces, first bytes, fingerprint ✓.
10. **Damaged case:** delete a big image, upload a large file, scan → that image shows ! Damaged, grey overwritten squares on its mini map, and the amber timeline step.
11. **Replay the scan** replays the same events; switching the dropdown to PDFs is instant (no new scan).
12. After restoring a file, R3 says the disk changed and offers **Scan again**.
