package introduction

import (
	"bytes"
	"encoding/binary"
	"reflect"
	"sort"
	"strconv"
	"testing"
	"time"
)

// The fixture states accepted offsets and integer bytes independently of the
// encoder. It supplies no durable ACK, fresh-root fact or registration authority.
func slotSnapshotWireFixture() (slotSnapshot, []byte) {
	snapshot := slotSnapshot{
		binding: Binding{NetworkID: [32]byte{1}, ProfileDigest: [32]byte{2}, ReceiverNodeID: [32]byte{3}, ReceiverDutyGeneration: 0x05060708},
		floor:   time.Unix(0x01020304, 0).UTC(),
		entries: map[[32]byte]time.Time{
			{8}: time.Unix(0x01020320, 0).UTC(),
			{7}: time.Unix(0x01020310, 0).UTC(),
		},
	}
	raw := make([]byte, 200)
	copy(raw[:8], []byte{'A', 'R', 'D', 'I', 'S', 'L', '0', '1'})
	raw[8], raw[40], raw[72] = 1, 2, 3
	copy(raw[108:112], []byte{5, 6, 7, 8})
	copy(raw[116:120], []byte{1, 2, 3, 4})
	raw[120], raw[160] = 7, 8
	copy(raw[156:160], []byte{1, 2, 3, 16})
	copy(raw[196:200], []byte{1, 2, 3, 32})
	return snapshot, raw
}

func TestSlotSnapshotMatchesIndependentCanonicalBytes(t *testing.T) {
	snapshot, expected := slotSnapshotWireFixture()
	// The first record survives while the second is inserted.
	if got := snapshot.encode(expected[:160], [32]byte{8}); !bytes.Equal(got, expected) {
		t.Fatal("claim changed canonical bytes")
	}
	if got := snapshot.encodeSorted(snapshot.entries, snapshot.floor); !bytes.Equal(got, expected) {
		t.Fatal("canonical binding, sorted hashes or original expiry bytes changed")
	}
	decoded := slotSnapshot{binding: snapshot.binding, entries: make(map[[32]byte]time.Time)}
	if err := decoded.decode(expected); err != nil {
		t.Fatal(err)
	}
	if decoded.floor != snapshot.floor || !reflect.DeepEqual(decoded.entries, snapshot.entries) {
		t.Fatal("decoder changed original expiries or the retained time floor")
	}
	if got := decoded.encodeSorted(decoded.entries, decoded.floor); !bytes.Equal(got, expected) {
		t.Fatal("canonical decode changed accepted bytes")
	}
}

func TestSlotSnapshotRefusesDamagedOrReboundBytes(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func([]byte) []byte
	}{
		{"magic", func(raw []byte) []byte { raw[0] = 'X'; return raw }},
		{"binding", func(raw []byte) []byte { raw[40] = 9; return raw }},
		{"generation", func(raw []byte) []byte { raw[111]++; return raw }},
		{"missing floor", func(raw []byte) []byte { clear(raw[112:120]); return raw }},
		{"overflow floor", func(raw []byte) []byte { raw[112] = 128; return raw }},
		{"empty hash", func(raw []byte) []byte { clear(raw[120:152]); return raw }},
		{"expired claim", func(raw []byte) []byte { copy(raw[152:160], raw[112:120]); return raw }},
		{"overflow expiry", func(raw []byte) []byte { raw[152] = 128; return raw }},
		{"duplicate hash", func(raw []byte) []byte { copy(raw[160:192], raw[120:152]); return raw }},
		{"unsorted hashes", func(raw []byte) []byte { raw[120], raw[160] = raw[160], raw[120]; return raw }},
		{"partial entry", func(raw []byte) []byte { return raw[:199] }},
		{"partial header", func(raw []byte) []byte { return raw[:119] }},
		{"trailing byte", func(raw []byte) []byte { return append(raw, 0) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			snapshot, raw := slotSnapshotWireFixture()
			decoded := slotSnapshot{binding: snapshot.binding, entries: make(map[[32]byte]time.Time)}
			if err := decoded.decode(test.change(raw)); err == nil {
				t.Fatal("damaged or rebound non-reclaim snapshot accepted")
			}
		})
	}
}

// Independent full-sort oracle retained from the original snapshot writer.
func (h *slotSnapshot) encodeSorted(entries map[[32]byte]time.Time, floor time.Time) []byte {
	raw := make([]byte, 0, slotHeaderSize+len(entries)*40)
	raw = append(raw, "ARDISL01"...)
	for _, id := range [][32]byte{h.binding.NetworkID, h.binding.ProfileDigest, h.binding.ReceiverNodeID} {
		raw = append(raw, id[:]...)
	}
	raw = binary.BigEndian.AppendUint64(raw, h.binding.ReceiverDutyGeneration)
	var seconds uint64
	if !floor.IsZero() {
		seconds = uint64(floor.Unix())
	}
	raw = binary.BigEndian.AppendUint64(raw, seconds)
	ids := make([][32]byte, 0, len(entries))
	for id := range entries {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(a, b int) bool { return bytes.Compare(ids[a][:], ids[b][:]) < 0 })
	for _, id := range ids {
		raw = append(raw, id[:]...)
		raw = binary.BigEndian.AppendUint64(raw, uint64(entries[id].Unix()))
	}
	return raw
}

// Compare encoding alone after Claim has built the live map.
func BenchmarkClaimEncoding(b *testing.B) {
	for _, count := range []int{1, 128, 1023} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			h, _ := slotSnapshotWireFixture()
			h.entries = make(map[[32]byte]time.Time, count+1)
			expiry := h.floor.Add(time.Minute)
			for i := 1; i <= count; i++ {
				var key [32]byte
				binary.BigEndian.PutUint64(key[:], uint64(i)<<54)
				h.entries[key] = expiry
			}
			previous := h.encodeSorted(h.entries, h.floor)
			digest := [32]byte{128, 1}
			h.entries[digest] = expiry
			if !bytes.Equal(h.encode(previous, digest), h.encodeSorted(h.entries, h.floor)) {
				b.Fatal("encoding differs")
			}
			b.Run("sort", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					h.encodeSorted(h.entries, h.floor)
				}
			})
			b.Run("insert", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					h.encode(previous, digest)
				}
			})
		})
	}
}
