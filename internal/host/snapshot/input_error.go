package snapshot

import "errors"

// ErrInvalidInput identifies an unavailable or unstable selected file.
var ErrInvalidInput = errors.New("document snapshot input is unavailable or unstable")

// ErrReadFailed identifies a physical error while reading the selected file.
var ErrReadFailed = errors.New("document snapshot read failed")
