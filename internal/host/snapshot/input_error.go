package snapshot

import "errors"

// ErrInvalidInput identifies an unavailable or unstable selected file.
var ErrInvalidInput = errors.New("document snapshot input is unavailable or unstable")
