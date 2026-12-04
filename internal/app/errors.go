package app

import "fmt"

// BadRequestError is a request that makes no sense, whatever is on the disk. The user sees its text.
type BadRequestError string

func (e BadRequestError) Error() string { return string(e) }

// BadRequest returns a BadRequestError.
func BadRequest(format string, a ...any) error { return BadRequestError(fmt.Sprintf(format, a...)) }
