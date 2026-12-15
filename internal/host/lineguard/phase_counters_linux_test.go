package lineguard

import (
	"encoding/binary"
	"testing"
)

// Build a meter independently of the operator's kernel encoder.
func TestLineMeterRequiresCompleteAccept(t *testing.T) {
	field := func(k uint16, v []byte) []byte {
		n := 4 + len(v)
		b := make([]byte, (n+3)&^3)
		binary.NativeEndian.PutUint16(b, uint16(n))
		binary.NativeEndian.PutUint16(b[2:], k)
		copy(b[4:], v)
		return b
	}
	name := func(k uint16, s string) []byte { return field(k, []byte(s+"\x00")) }
	expr := func(n string, v []byte) []byte { return field(1, append(name(1, n), field(2, v)...)) }
	quota := expr("quota", append(field(1, binary.BigEndian.AppendUint64(nil, 300)), field(2, make([]byte, 4))...))
	counter := func(n uint64) []byte { return expr("counter", field(1, binary.BigEndian.AppendUint64(nil, n))) }
	verdict := func(k byte) []byte {
		return expr("immediate", append(field(1, make([]byte, 4)), field(2, field(2, field(1, []byte{0, 0, 0, k})))...))
	}
	rule := func(parts ...[]byte) []byte {
		var list []byte
		for _, part := range parts {
			list = append(list, part...)
		}
		return append(append(name(1, "line"), name(2, "work")...), field(4, list)...)
	}
	// Exact use of the last byte can still have a clean phase boundary.
	// A depleted quota with fewer accepted bytes must stop the line.
	flagged := func(mask uint32) []byte {
		return expr("quota", append(field(1, binary.BigEndian.AppendUint64(nil, 300)), field(2, binary.BigEndian.AppendUint32(nil, mask))...))
	}
	if parseMeter(rule(flagged(2), counter(300), verdict(1)), new([2]meter)) != nil {
		t.Fatal("exact charge refused")
	}
	for _, flags := range []uint32{1, 2, 3, 4} {
		if parseMeter(rule(flagged(flags), counter(280), verdict(1)), new([2]meter)) == nil {
			t.Fatal("invalid or depleted quota", flags)
		}
	}
	valid := rule(quota, counter(280), verdict(1))
	var meters [2]meter
	if parseMeter(valid, &meters) != nil || meters[0] != (meter{300, 280}) || parseMeter(valid, &meters) == nil {
		t.Fatal("duplicate or invalid meter", meters)
	}
	for i, b := range [][]byte{valid[:len(valid)-1], rule(quota, counter(1)), rule(quota, counter(10), verdict(0)), rule(counter(1), quota, verdict(1)), rule(quota, counter(301), verdict(1)), rule(quota, counter(2), counter(2), verdict(1))} {
		if parseMeter(b, new([2]meter)) == nil {
			t.Fatal("accepted invalid meter", i)
		}
	}
}
