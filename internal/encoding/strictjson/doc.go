// Package strictjson validates local JSON declarations. DecodeObject checks
// recursive exact field names, unique keys and fixed array lengths.
// DecodeDeclaration checks a caller-supplied set of required non-null top-level
// fields, then preserves ordinary encoding/json behavior for typed decoding.
package strictjson
