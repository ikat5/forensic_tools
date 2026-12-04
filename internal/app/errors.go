package app

import (
	"errors"
	"fmt"
)

// ErrBadRequest marks a request that makes no sense, whatever is on the disk.
var ErrBadRequest = errors.New("bad request")

// BadRequest returns an ErrBadRequest with a reason.
func BadRequest(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBadRequest, fmt.Sprintf(format, a...))
}
