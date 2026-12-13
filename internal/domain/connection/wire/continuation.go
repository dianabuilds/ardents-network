package wire

import (
	"crypto/sha256"
	"encoding/binary"
)

func (v Continuation) valid(kind byte) bool {
	return (v.Sender == RolePublisher || kind == kindReceipt && v.Sender == RoleInitiator) &&
		v.Generation != 0 && v.Sequence != 0 && v.Revision != 0 && v.Until > 0 && v.Recovery > 0 && v.Recovery <= v.Until &&
		v.Logical != [32]byte{} && v.Attachment != [32]byte{} && v.Publication != [32]byte{} && v.Previous != [32]byte{}
}

func (v Continuation) encode(b []byte) {
	b[0] = byte(v.Sender)
	for i, n := range [...]uint64{v.Generation, v.Sequence, v.Revision, uint64(v.Until), uint64(v.Recovery)} {
		binary.BigEndian.PutUint64(b[1+8*i:], n)
	}
	copy(b[41:73], v.Logical[:])
	copy(b[73:105], v.Attachment[:])
	copy(b[105:137], v.Publication[:])
	copy(b[137:], v.Previous[:])
}
func (v *Continuation) decode(b []byte) {
	v.Sender = Role(b[0])
	v.Generation = binary.BigEndian.Uint64(b[1:])
	v.Sequence = binary.BigEndian.Uint64(b[9:])
	v.Revision = binary.BigEndian.Uint64(b[17:])
	v.Until = int64(binary.BigEndian.Uint64(b[25:]))
	v.Recovery = int64(binary.BigEndian.Uint64(b[33:]))
	copy(v.Logical[:], b[41:73])
	copy(v.Attachment[:], b[73:105])
	copy(v.Publication[:], b[105:137])
	copy(v.Previous[:], b[137:])
}

// ReceiptCommitment binds the next decision to the canonical final receipt.
func (v Continuation) ReceiptCommitment() ([32]byte, error) {
	if v.Sender != RolePublisher {
		return [32]byte{}, ErrInvalidRecord
	}
	raw, err := encodeEnvelope(Record{Receipt: &v}, MaximumContinuousDataBytes, nil)
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(raw), nil
}
