package artifacts

import "errors"

// ErrInput reports an unavailable or invalid original artifact input.
var ErrInput = errors.New("original source preparation input unavailable")
