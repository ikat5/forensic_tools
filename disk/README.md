# disk/

This folder holds the virtual disk lab. It starts empty.

Run `make lab` (or `bash scripts/setup_lab.sh`) to create:

- `lab.img`         — the 100 MB ext4 virtual disk (with deleted files inside)
- `sample_files/`   — the original files, kept so you can verify recovery

Both are git-ignored and safe to delete; recreate them any time with `make lab`.
