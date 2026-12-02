package canonicaldigest

import "encoding/hex"

// Decode decodes exactly 32 bytes from canonical lowercase hex. It reports
// whether the input is well-formed and returns the zero value otherwise; each
// caller owns its error classification and zero-value policy.
func Decode(value string) ([32]byte, bool) {
	var digest [32]byte
	if len(value) != hex.EncodedLen(len(digest)) {
		return digest, false
	}
	// hex.Decode accepts uppercase. Exclude it before decoding directly into
	// the result so a current-generation check needs no temporary encodings.
	for i := 0; i < len(value); i++ {
		if value[i] >= 'A' && value[i] <= 'F' {
			return digest, false
		}
	}
	if _, err := hex.Decode(digest[:], []byte(value)); err != nil {
		return [32]byte{}, false
	}
	return digest, true
}

// Valid reports whether value is canonical lowercase hex of exactly 32 bytes.
// It is the validation-only projection of Decode and admits the same inputs.
func Valid(value string) bool {
	_, ok := Decode(value)
	return ok
}
