package app

import (
	"recovery-lab/internal/recovery"
	"recovery-lab/internal/storage"
)

// Recover finds permanently deleted files and brings them back.
type Recover struct {
	*recovery.Recovery
	src storage.Source
}

// Disks lists what can be scanned.
func (r *Recover) Disks() []storage.SourceInfo { return []storage.SourceInfo{r.src.Describe()} }
