#!/usr/bin/env bash
# setup_lab.sh - builds the self-contained recovery lab.
#
# It creates a 100 MB ext4 virtual disk at disk/lab.img, generates valid sample
# files of every supported type, writes them into the disk, and then deletes a
# subset so you have something to recover.
#
# Needs: go, and e2fsprogs (mke2fs + debugfs). No root required.
#
#   ./scripts/setup_lab.sh

set -euo pipefail
cd "$(dirname "$0")/.."   # project root

DISK="disk/lab.img"
SAMPLES="disk/sample_files"
SIZE_MB=100

echo "=============================================================="
echo " Recovery Lab setup"
echo "=============================================================="

# 1. sanity check for e2fsprogs
for tool in mke2fs debugfs; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "error: '$tool' not found. Install e2fsprogs:"
    echo "   Debian/Ubuntu : sudo apt-get install e2fsprogs"
    echo "   Fedora        : sudo dnf install e2fsprogs"
    echo "   macOS         : this lab needs Linux (ext4 tooling)"
    exit 1
  fi
done

# 2. generate valid sample files (pure Go, no real user data)
echo
echo "[1/4] generating sample files"
go run ./cmd/labsetup "$SAMPLES"

# 3. build a fresh 100 MB ext4 virtual disk
echo
echo "[2/4] creating ${SIZE_MB} MB ext4 virtual disk at $DISK"
rm -f "$DISK"
mke2fs -t ext4 -F -b 4096 -I 256 "$DISK" "${SIZE_MB}m" >/dev/null 2>&1
echo "      done"

# 4. write every sample file into the disk (no mount, no root)
echo
echo "[3/4] writing files into the virtual disk"
for f in "$SAMPLES"/*; do
  name="$(basename "$f")"
  debugfs -w -R "write $f $name" "$DISK" >/dev/null 2>&1
  echo "      + $name"
done

# 5. delete a subset so there is something to recover
echo
echo "[4/4] deleting a subset (simulating accidental deletion)"
DELETE=(vacation.jpg lecture.mp4 report.pdf notes.docx server.go backup.tar.gz database.sqlite)
for name in "${DELETE[@]}"; do
  debugfs -w -R "rm $name" "$DISK" >/dev/null 2>&1
  echo "      - $name  (deleted)"
done

echo
echo "=============================================================="
echo " Lab ready:  $DISK  (${SIZE_MB} MB)"
echo "--------------------------------------------------------------"
echo " Still present : diagram.png, song.mp3"
echo " Deleted       : vacation.jpg, lecture.mp4, report.pdf,"
echo "                 notes.docx, server.go, backup.tar.gz,"
echo "                 database.sqlite"
echo "=============================================================="
echo
echo " Now try recovering. Examples:"
echo "   go run ./cmd/recover --image $DISK --want \"my photos\""
echo "   go run ./cmd/recover --image $DISK --want \"pdf and docs\""
echo "   go run ./cmd/recover --image $DISK --want everything"
echo
echo " (originals are kept in $SAMPLES so you can verify with sha256sum)"
