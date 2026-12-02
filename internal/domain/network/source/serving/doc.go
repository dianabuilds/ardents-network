// Package serving owns the Direct-Origin Source operation. It reads and
// closes startup inputs, opens Network State and joins serving before handing
// completion back to State. The command emits bounded events. State owns
// signed authority and participation.
package serving
