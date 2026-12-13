package introduction

import (
	"bytes"
	"encoding/binary"
	"errors"
	"time"
)

const (
	slotHeaderSize = 120
	slotEntrySize  = 40
	slotMaximum    = 1024
)

// Binding is the exact public duty binding of one independent Route history.
// It is not a Network authority observation.
type Binding struct {
	NetworkID, ProfileDigest, ReceiverNodeID [32]byte
	ReceiverDutyGeneration                   uint64
}

// slotSnapshot owns the canonical binding, hashed slots and original expiry
// floor representation. It grants no durable or live registration authority.
// History supplies the actual independently leased and committed storage.
type slotSnapshot struct {
	binding Binding
	entries map[[32]byte]time.Time
	floor   time.Time
}

// encode writes an empty snapshot or merges one claim into the verified,
// strictly ordered previous snapshot. The candidate map supplies the exact
// record count and the new expiry. Existing expiries are whole seconds, so
// comparison with the floor selects exactly the survivors retained by Claim.
func (h slotSnapshot) encode(previous []byte, digest [32]byte) []byte {
	raw := make([]byte, 0, slotHeaderSize+len(h.entries)*slotEntrySize)
	raw = append(raw, "ARDISL01"...)
	for _, id := range [][32]byte{h.binding.NetworkID, h.binding.ProfileDigest, h.binding.ReceiverNodeID} {
		raw = append(raw, id[:]...)
	}
	raw = binary.BigEndian.AppendUint64(raw, h.binding.ReceiverDutyGeneration)
	var seconds uint64
	if !h.floor.IsZero() {
		seconds = uint64(h.floor.Unix())
	}
	raw = binary.BigEndian.AppendUint64(raw, seconds)
	if len(h.entries) == 0 {
		return raw
	}
	expiry := h.entries[digest]
	appendClaim := func(dst []byte) []byte {
		dst = append(dst, digest[:]...)
		return binary.BigEndian.AppendUint64(dst, uint64(expiry.Unix()))
	}
	inserted := false
	for records := previous[slotHeaderSize:]; len(records) > 0; records = records[slotEntrySize:] {
		record := records[:slotEntrySize]
		if binary.BigEndian.Uint64(record[32:]) <= seconds {
			continue
		}
		if !inserted && bytes.Compare(digest[:], record[:32]) < 0 {
			raw = appendClaim(raw)
			inserted = true
		}
		raw = append(raw, record...)
	}
	if !inserted {
		raw = appendClaim(raw)
	}
	return raw
}

func (h *slotSnapshot) decode(raw []byte) error {
	header := slotSnapshot{binding: h.binding}.encode(nil, [32]byte{})
	if len(raw) < slotHeaderSize || (len(raw)-slotHeaderSize)%slotEntrySize != 0 || !bytes.Equal(raw[:112], header[:112]) {
		return errors.New("introduction history damaged or rebound")
	}
	seconds := binary.BigEndian.Uint64(raw[112:120])
	if seconds > 1<<63-1 {
		return errors.New("introduction time floor invalid")
	}
	if seconds != 0 {
		h.floor = time.Unix(int64(seconds), 0).UTC()
	}
	if len(raw) > slotHeaderSize && seconds == 0 {
		return errors.New("introduction claimed history lacks time floor")
	}
	var previous [32]byte
	for offset := slotHeaderSize; offset < len(raw); offset += slotEntrySize {
		var digest [32]byte
		copy(digest[:], raw[offset:offset+32])
		expiry := binary.BigEndian.Uint64(raw[offset+32 : offset+slotEntrySize])
		if digest == [32]byte{} || expiry <= seconds || expiry > 1<<63-1 || (offset != slotHeaderSize && bytes.Compare(previous[:], digest[:]) >= 0) {
			return errors.New("introduction history entry invalid")
		}
		h.entries[digest] = time.Unix(int64(expiry), 0).UTC()
		previous = digest
	}
	return nil
}
