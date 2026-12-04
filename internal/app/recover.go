package app

import "recovery-lab/internal/recovery"

// Recover finds permanently deleted files and brings them back.
type Recover struct{ *recovery.Recovery }
