package strictjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// ErrDeclaration reports an invalid required-field declaration. Its text is
// retained for compatibility with the original artifact decoder.
var ErrDeclaration = errors.New("original source preparation input unavailable")

// DecodeDeclaration requires exactly the named, unique, non-null top-level JSON
// fields, then uses ordinary encoding/json decoding for the destination. Repeated
// required names are equivalent to one name. Nested values retain encoding/json
// behavior, including custom UnmarshalJSON methods and partial destination
// updates on a type error. Every failure returns ErrDeclaration.
//
// DecodeObject provides the separate recursive exact-field and array grammar;
// callers that require both checks must continue to apply both.
func DecodeDeclaration(raw []byte, value any, fields ...string) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return ErrDeclaration
	}
	wanted, seen := map[string]bool{}, map[string]bool{}
	for _, field := range fields {
		wanted[field] = true
	}
	for d.More() {
		token, err := d.Token()
		field, ok := token.(string)
		if err != nil || !ok || !wanted[field] || seen[field] {
			return ErrDeclaration
		}
		seen[field] = true
		var body json.RawMessage
		if d.Decode(&body) != nil || bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
			return ErrDeclaration
		}
	}
	last, err := d.Token()
	if err != nil || last != json.Delim('}') || len(seen) != len(wanted) {
		return ErrDeclaration
	}
	if _, err := d.Token(); err != io.EOF {
		return ErrDeclaration
	}
	if json.Unmarshal(raw, value) != nil {
		return ErrDeclaration
	}
	return nil
}
