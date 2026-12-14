package wire

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"strings"
	"testing"
)

// independentEnvelope spells the accepted wire contract without the encoder's
// constants or payload builders. These fixtures confer no stream authority.
func independentEnvelope(kind byte, payload []byte) []byte {
	body := []byte{0, 3, kind, 37}
	body = append(body, "ardents-service-connection-profile-v3"...)
	body = append(body, payload...)
	wire := []byte("ardents-service-connection-v3\x00")
	wire = binary.BigEndian.AppendUint16(wire, uint16(len(body)))
	return append(wire, body...)
}

func independentOffsets(generation, offset uint64) []byte {
	b := binary.BigEndian.AppendUint64(nil, generation)
	return binary.BigEndian.AppendUint64(b, offset)
}

func TestOffsetRecordsDistinguishZeroGenerationFromWrongLength(t *testing.T) {
	for _, record := range []struct {
		kind byte
		name string
	}{{5, "Acknowledgement"}, {6, "Terminal"}} {
		payload := independentOffsets(0, 5)
		for _, test := range []struct {
			payload []byte
			field   string
		}{{payload, "attachment generation"}, {payload[:15], "length"}} {
			decoded, err := Read(bytes.NewReader(independentEnvelope(record.kind, test.payload)))
			want := "native " + record.name + " " + test.field + " is invalid"
			if decoded != (Record{}) || !errors.Is(err, ErrInvalidRecord) || !strings.HasSuffix(err.Error(), "\n"+want) {
				t.Errorf("%s: record = %+v, error = %v, want %q", record.name, decoded, err, want)
			}
		}
	}
}

func TestRecordIndependentEncodings(t *testing.T) {
	t.Parallel()
	challenge := Challenge{Network: [32]byte{1}, Target: [32]byte{2}, InstanceGeneration: 3,
		Context: [32]byte{4}, Nonce: [32]byte{5}}
	challengeBytes := append(append([]byte(nil), challenge.Network[:]...), challenge.Target[:]...)
	challengeBytes = binary.BigEndian.AppendUint64(challengeBytes, 3)
	challengeBytes = append(challengeBytes, challenge.Context[:]...)
	challengeBytes = append(challengeBytes, challenge.Nonce[:]...)
	proof := Proof{ChallengeDigest: sha256.Sum256(independentEnvelope(1, challengeBytes)), Signature: [64]byte{6}}
	proofBytes := append(append([]byte(nil), proof.ChallengeDigest[:]...), proof.Signature[:]...)
	dataBytes := append(independentOffsets(7, 8), 0, 2, 9, 10)
	cases := []struct {
		name   string
		record Record
		wire   []byte
	}{
		{"challenge", Record{Challenge: &challenge}, independentEnvelope(1, challengeBytes)},
		{"proof", Record{Proof: &proof}, independentEnvelope(2, proofBytes)},
		{"data", Record{Data: &Data{7, 8, []byte{9, 10}}}, independentEnvelope(4, dataBytes)},
		{"ack", Record{Acknowledgement: &Acknowledgement{7, 10, false, false}}, independentEnvelope(5, independentOffsets(7, 10))},
		{"receipt", Record{Acknowledgement: &Acknowledgement{7, 10, true, false}}, independentEnvelope(5, append(independentOffsets(7, 10), 1))},
		{"confirmation", Record{Acknowledgement: &Acknowledgement{7, 10, true, true}}, independentEnvelope(5, append(independentOffsets(7, 10), 2))},
		{"terminal", Record{Terminal: &Terminal{7, 10}}, independentEnvelope(6, independentOffsets(7, 10))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var encoded bytes.Buffer
			if err := Write(&encoded, tc.record); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(encoded.Bytes(), tc.wire) {
				t.Fatalf("wire differs: %x vs %x", encoded.Bytes(), tc.wire)
			}
			decoded, err := Read(bytes.NewReader(tc.wire))
			if err != nil || !reflect.DeepEqual(decoded, tc.record) {
				t.Fatalf("decoded=%+v error=%v", decoded, err)
			}
		})
	}
	digest, err := ChallengeDigest(challenge)
	if err != nil || digest != proof.ChallengeDigest {
		t.Fatalf("challenge transcript differs: %x %v", digest, err)
	}
}

func TestContinuityIndependentTranscript(t *testing.T) {
	t.Parallel()
	key, context, exporter := [32]byte{1}, [32]byte{2}, [32]byte{3}
	nonceMAC := hmac.New(sha256.New, key[:])
	nonceMAC.Write([]byte("ardents-service-connection-nonce-v3\x00"))
	nonceMAC.Write([]byte{1})
	nonceMAC.Write(binary.BigEndian.AppendUint64(nil, 4))
	nonceMAC.Write(exporter[:])
	transcript := []byte{1}
	for _, n := range []uint64{4, 5, 6, 7} {
		transcript = binary.BigEndian.AppendUint64(transcript, n)
	}
	transcript = append(transcript, nonceMAC.Sum(nil)...)
	transcript = append(transcript, context[:]...)
	transcript = append(transcript, exporter[:]...)
	mac := hmac.New(sha256.New, key[:])
	mac.Write([]byte("ardents-service-connection-continuity-v3\x00"))
	mac.Write(transcript)
	independent := independentEnvelope(3, append(transcript, mac.Sum(nil)...))
	c, err := NewContinuity(key, RoleInitiator, 4, 5, 6, 7, context, exporter)
	if err != nil {
		t.Fatal(err)
	}
	var wire bytes.Buffer
	if err := Write(&wire, Record{Continuity: &c}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(wire.Bytes(), independent) {
		t.Fatal("continuity encoding/domain differs")
	}
	if err := VerifyContinuity(key, c, RoleInitiator, 4, context, exporter); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*Continuity){
		func(c *Continuity) { c.Role = RolePublisher }, func(c *Continuity) { c.AttachmentGeneration++ },
		func(c *Continuity) { c.SendBase++ }, func(c *Continuity) { c.SendEnd++ }, func(c *Continuity) { c.ReceiveNext++ },
		func(c *Continuity) { c.Nonce[0]++ }, func(c *Continuity) { c.Context[0]++ },
		func(c *Continuity) { c.ExporterCommitment[0]++ }, func(c *Continuity) { c.MAC[0]++ },
	} {
		changed := c
		mutate(&changed)
		if VerifyContinuity(key, changed, RoleInitiator, 4, context, exporter) == nil {
			t.Fatal("altered authenticated field accepted")
		}
	}
	if _, err := NewContinuity([32]byte{}, RoleInitiator, 1, 0, 0, 0, context, exporter); err == nil {
		t.Fatal("absent continuity secret accepted")
	}
	if VerifyContinuity(key, c, 0, 4, context, exporter) == nil {
		t.Fatal("unknown expected role accepted")
	}
}

func TestRecordRefusesMalformedAndTruncatedInputs(t *testing.T) {
	t.Parallel()
	valid := independentEnvelope(4, append(independentOffsets(1, 0), 0, 1, 42))
	for end := range valid {
		if _, err := Read(bytes.NewReader(valid[:end])); err == nil || errors.Is(err, ErrInvalidRecord) {
			t.Fatalf("truncation at %d was accepted or classified as a complete contradiction: %v", end, err)
		}
	}
	bodyAt := len("ardents-service-connection-v3\x00") + 2
	for _, at := range []int{0, bodyAt, bodyAt + 1, bodyAt + 2, bodyAt + 3, bodyAt + 4, len(valid) - 2} {
		changed := append([]byte(nil), valid...)
		changed[at] ^= 127
		if _, err := Read(bytes.NewReader(changed)); !errors.Is(err, ErrInvalidRecord) {
			t.Fatalf("complete mutation at %d was not an integrity violation: %v", at, err)
		}
	}
	for _, wire := range [][]byte{
		independentEnvelope(7, independentOffsets(1, 0)),
		independentEnvelope(6, append(independentOffsets(1, 0), 0)),
		independentEnvelope(5, append(independentOffsets(1, 0), 0)),
		independentEnvelope(5, append(independentOffsets(1, 0), 3)),
		independentEnvelope(4, append(independentOffsets(1, math.MaxUint64), 0, 1, 42)),
		independentEnvelope(4, append(independentOffsets(1, 0), 0, 0)),
		independentEnvelope(4, append(append(independentOffsets(1, 0), 0x40, 1), make([]byte, 16385)...)),
		independentEnvelope(6, independentOffsets(0, 0)),
	} {
		if _, err := Read(bytes.NewReader(wire)); !errors.Is(err, ErrInvalidRecord) {
			t.Fatal("invalid length/range/marker was not an integrity violation", err)
		}
	}
	if _, err := Read(nil); err == nil {
		t.Fatal("nil reader accepted")
	}
	old := append([]byte(nil), valid...)
	old[len("ardents-service-connection-v")] = '2'
	if _, err := Read(bytes.NewReader(old)); !errors.Is(err, ErrInvalidRecord) {
		t.Fatal("old record was not an integrity violation", err)
	}
}

func TestContinuousDataRetainsExactOffsetAndPayloadAtLimit(t *testing.T) {
	payload := bytes.Repeat([]byte{7}, MaximumContinuousDataBytes+1)
	data := Data{AttachmentGeneration: 1, Offset: 256 << 20, Payload: payload[:MaximumContinuousDataBytes]}
	record := Record{Data: &data}
	var encoded bytes.Buffer
	if err := Write(&encoded, record); err == nil || encoded.Len() != 0 {
		t.Fatal("bounded writer accepted a continuous-size Data record")
	}
	if err := WriteContinuousRecord(&encoded, record); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadStream(bytes.NewReader(encoded.Bytes())); !errors.Is(err, ErrInvalidRecord) {
		t.Fatal("bounded reader accepted a continuous-size Data record", err)
	}
	got, err := ReadContinuousStream(&encoded)
	if err != nil || got.Data == nil || got.Data.Offset != data.Offset || !bytes.Equal(got.Data.Payload, data.Payload) {
		t.Fatal("continuous Data lost its exact offset or payload", err)
	}
	data.Payload = payload
	if err := WriteContinuousRecord(&encoded, record); err == nil || encoded.Len() != 0 {
		t.Fatal("continuous writer accepted Data above its record limit")
	}
	if _, err := ReadContinuousStream(bytes.NewReader(independentEnvelope(7, independentOffsets(1, 0)))); !errors.Is(err, ErrInvalidRecord) {
		t.Fatal("continuous reader accepted a retired kind", err)
	}
}

type failedRecordReader struct{ cause error }

func (r failedRecordReader) Read([]byte) (int, error) { return 0, r.cause }

func TestRecordRetainsPhysicalFailureAtEveryReadBoundary(t *testing.T) {
	t.Parallel()
	valid := independentEnvelope(4, append(independentOffsets(1, 0), 0, 1, 42))
	cause := errors.New("original physical read failure")
	for end := range valid {
		reader := io.MultiReader(bytes.NewReader(valid[:end]), failedRecordReader{cause})
		if _, err := ReadStream(reader); !errors.Is(err, cause) || errors.Is(err, ErrInvalidRecord) {
			t.Fatalf("physical failure at %d lost its cause or became an integrity violation: %v", end, err)
		}
	}
	// A complete contradiction is already observable before the failed next
	// physical read. Its rejection must not wait for more bytes or be hidden by
	// that later failure.
	badPrefix := []byte("ardents-service-connection-v2\x00")
	reader := io.MultiReader(bytes.NewReader(badPrefix), failedRecordReader{cause})
	if _, err := Read(reader); !errors.Is(err, ErrInvalidRecord) || errors.Is(err, cause) {
		t.Fatalf("complete invalid prefix was masked by a later reader failure: %v", err)
	}
}

type shortRecordWriter struct {
	calls   int
	failure error
}

func (w *shortRecordWriter) Write(p []byte) (int, error) { w.calls++; return len(p) - 1, w.failure }

func TestRecordWriteRefusesBeforeEffectsAndRetainsShortWrite(t *testing.T) {
	w := &shortRecordWriter{}
	for _, r := range []Record{
		{}, {Terminal: &Terminal{1, 0}, Data: &Data{1, 0, []byte{1}}},
		{Data: &Data{1, math.MaxUint64, []byte{1}}},
		{Acknowledgement: &Acknowledgement{1, 0, false, true}},
	} {
		if err := Write(w, r); err == nil {
			t.Fatal("invalid record accepted")
		}
	}
	if w.calls != 0 {
		t.Fatal("invalid record emitted bytes")
	}
	r := Record{Terminal: &Terminal{1, 0}}
	if err := Write(w, r); !errors.Is(err, io.ErrShortWrite) || w.calls != 1 {
		t.Fatalf("short write=%v calls=%d", err, w.calls)
	}
	w.failure = errors.New("physical output failed")
	if err := Write(w, r); err != w.failure {
		t.Fatalf("physical failure replaced: %v", err)
	}
	if err := Write(nil, r); err == nil {
		t.Fatal("nil writer accepted")
	}
}

func TestStreamRecordRefusesAuthenticationAndPreservesFraming(t *testing.T) {
	c := Challenge{Network: [32]byte{1}, Target: [32]byte{2}, InstanceGeneration: 3, Context: [32]byte{4}, Nonce: [32]byte{5}}
	var wire bytes.Buffer
	if err := Write(&wire, Record{Challenge: &c}); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadStream(&wire); !errors.Is(err, ErrInvalidRecord) {
		t.Fatal("challenge entered Application direction or lost its integrity classification", err)
	}
	first := independentEnvelope(4, append(independentOffsets(1, 0), 0, 1, 42))
	second := independentEnvelope(6, independentOffsets(1, 1))
	reader := bytes.NewReader(append(first, second...))
	if r, err := ReadStream(reader); err != nil || r.Data == nil || r.Data.Payload[0] != 42 {
		t.Fatal("data framing differs")
	}
	if r, err := ReadStream(reader); err != nil || r.Terminal == nil || r.Terminal.Offset != 1 || reader.Len() != 0 {
		t.Fatal("terminal framing differs")
	}
}

// TestRecordSingleAllocationEnvelopeIsByteExact proves the single-allocation
// envelope (audit SW-1) emits the identical canonical bytes as the independent
// contract oracle for every kind and at the allocation boundaries, and that a
// decode/re-encode replay reproduces exactly the same bytes.
func TestRecordSingleAllocationEnvelopeIsByteExact(t *testing.T) {
	t.Parallel()
	challenge := Challenge{Network: [32]byte{1}, Target: [32]byte{2}, InstanceGeneration: 3, Context: [32]byte{4}, Nonce: [32]byte{5}}
	challengePayload := append(append([]byte(nil), challenge.Network[:]...), challenge.Target[:]...)
	challengePayload = binary.BigEndian.AppendUint64(challengePayload, challenge.InstanceGeneration)
	challengePayload = append(challengePayload, challenge.Context[:]...)
	challengePayload = append(challengePayload, challenge.Nonce[:]...)
	proof := Proof{ChallengeDigest: sha256.Sum256(independentEnvelope(1, challengePayload)), Signature: [64]byte{6}}
	proofPayload := append(append([]byte(nil), proof.ChallengeDigest[:]...), proof.Signature[:]...)
	continuity, err := NewContinuity([32]byte{1}, RolePublisher, 4, 5, 6, 7, [32]byte{2}, [32]byte{3})
	if err != nil {
		t.Fatal(err)
	}
	continuityPayload := append(continuityTranscript(continuity), continuity.MAC[:]...)

	type fixture struct {
		name    string
		record  Record
		kind    byte
		payload []byte
	}
	records := []fixture{
		{"challenge", Record{Challenge: &challenge}, 1, challengePayload},
		{"proof", Record{Proof: &proof}, 2, proofPayload},
		{"continuity", Record{Continuity: &continuity}, 3, continuityPayload},
		{"ack", Record{Acknowledgement: &Acknowledgement{7, 10, false, false}}, 5, independentOffsets(7, 10)},
		{"receipt", Record{Acknowledgement: &Acknowledgement{7, 10, true, false}}, 5, append(independentOffsets(7, 10), 1)},
		{"confirmation", Record{Acknowledgement: &Acknowledgement{7, 10, true, true}}, 5, append(independentOffsets(7, 10), 2)},
		{"terminal", Record{Terminal: &Terminal{7, 10}}, 6, independentOffsets(7, 10)},
	}
	// Data at every allocation boundary, including the maximum body whose length
	// header exceeds one byte.
	for _, size := range []int{1, 2, 255, 256, MaximumDataBytes - 1, MaximumDataBytes} {
		payload := bytes.Repeat([]byte{0xAB}, size)
		dataPayload := append(independentOffsets(7, 8), byte(size>>8), byte(size))
		records = append(records, fixture{fmt.Sprintf("data-%d", size), Record{Data: &Data{7, 8, payload}}, 4, append(dataPayload, payload...)})
	}
	for _, tc := range records {
		t.Run(tc.name, func(t *testing.T) {
			want := independentEnvelope(tc.kind, tc.payload)
			var encoded bytes.Buffer
			if err := Write(&encoded, tc.record); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(encoded.Bytes(), want) {
				t.Fatalf("envelope differs from independent oracle:\n%x\n%x", encoded.Bytes(), want)
			}
			decoded, err := Read(bytes.NewReader(want))
			if err != nil {
				t.Fatal(err)
			}
			var replay bytes.Buffer
			if err := Write(&replay, decoded); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(replay.Bytes(), want) {
				t.Fatal("decode/re-encode replay differs from the original canonical bytes")
			}
		})
	}
	digest, err := ChallengeDigest(challenge)
	if err != nil {
		t.Fatal(err)
	}
	if digest != sha256.Sum256(independentEnvelope(1, challengePayload)) {
		t.Fatal("challenge digest differs from the independent canonical envelope hash")
	}
}

// TestRecordDecodedPayloadIsIndependentPerRead proves removing the receive-side
// payload copy (audit SW-1) keeps each Read's payload independent: separate reads
// share no mutable buffer and never alter the source envelope.
func TestRecordDecodedPayloadIsIndependentPerRead(t *testing.T) {
	t.Parallel()
	wire := independentEnvelope(4, append(append(independentOffsets(1, 0), 0, 3), 1, 2, 3))
	first, err := Read(bytes.NewReader(wire))
	if err != nil {
		t.Fatal(err)
	}
	second, err := Read(bytes.NewReader(wire))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Data.Payload, []byte{1, 2, 3}) || !bytes.Equal(second.Data.Payload, []byte{1, 2, 3}) {
		t.Fatal("decoded payload differs from the canonical bytes")
	}
	first.Data.Payload[0] = 99
	if second.Data.Payload[0] != 1 {
		t.Fatal("separate reads share a mutable payload buffer")
	}
	if wire[len(wire)-3] != 1 {
		t.Fatal("decoding mutated the source envelope")
	}
}

// TestRecordDirectValidationPreservesRefusalGrammar proves validating decoded
// fields directly (audit SW-1) refuses exactly the same malformed Challenge,
// Proof and Continuity records, with the same messages, as the former
// re-encoding validator — on both the encode and decode sides.
func TestRecordDirectValidationPreservesRefusalGrammar(t *testing.T) {
	t.Parallel()
	challenge := Challenge{Network: [32]byte{1}, Target: [32]byte{2}, InstanceGeneration: 3, Context: [32]byte{4}, Nonce: [32]byte{5}}
	proof := Proof{ChallengeDigest: [32]byte{1}, Signature: [64]byte{2}}
	continuity := Continuity{Role: RoleInitiator, AttachmentGeneration: 4, SendBase: 5, SendEnd: 6, ReceiveNext: 7,
		Nonce: [32]byte{1}, Context: [32]byte{2}, ExporterCommitment: [32]byte{3}, MAC: [32]byte{4}}
	cases := []struct {
		name          string
		base          Record
		message       string
		mutateRecord  func(Record) Record
		mutatePayload func([]byte)
	}{
		{"challenge-network", Record{Challenge: &challenge}, "native InstanceChallenge is invalid",
			func(r Record) Record { c := *r.Challenge; c.Network = [32]byte{}; return Record{Challenge: &c} },
			func(p []byte) { clear(p[0:32]) }},
		{"challenge-target", Record{Challenge: &challenge}, "native InstanceChallenge is invalid",
			func(r Record) Record { c := *r.Challenge; c.Target = [32]byte{}; return Record{Challenge: &c} },
			func(p []byte) { clear(p[32:64]) }},
		{"challenge-generation", Record{Challenge: &challenge}, "native InstanceChallenge is invalid",
			func(r Record) Record { c := *r.Challenge; c.InstanceGeneration = 0; return Record{Challenge: &c} },
			func(p []byte) { clear(p[64:72]) }},
		{"challenge-context", Record{Challenge: &challenge}, "native InstanceChallenge is invalid",
			func(r Record) Record { c := *r.Challenge; c.Context = [32]byte{}; return Record{Challenge: &c} },
			func(p []byte) { clear(p[72:104]) }},
		{"challenge-nonce", Record{Challenge: &challenge}, "native InstanceChallenge is invalid",
			func(r Record) Record { c := *r.Challenge; c.Nonce = [32]byte{}; return Record{Challenge: &c} },
			func(p []byte) { clear(p[104:136]) }},
		{"proof-digest", Record{Proof: &proof}, "native InstanceProof is invalid",
			func(r Record) Record { p := *r.Proof; p.ChallengeDigest = [32]byte{}; return Record{Proof: &p} },
			func(p []byte) { clear(p[0:32]) }},
		{"proof-signature", Record{Proof: &proof}, "native InstanceProof is invalid",
			func(r Record) Record { p := *r.Proof; p.Signature = [64]byte{}; return Record{Proof: &p} },
			func(p []byte) { clear(p[32:96]) }},
		{"continuity-role", Record{Continuity: &continuity}, "native Continuity is invalid",
			func(r Record) Record { c := *r.Continuity; c.Role = 0; return Record{Continuity: &c} },
			func(p []byte) { p[0] = 0 }},
		{"continuity-generation", Record{Continuity: &continuity}, "native Continuity is invalid",
			func(r Record) Record { c := *r.Continuity; c.AttachmentGeneration = 0; return Record{Continuity: &c} },
			func(p []byte) { clear(p[1:9]) }},
		{"continuity-offsets", Record{Continuity: &continuity}, "native Continuity is invalid",
			func(r Record) Record { c := *r.Continuity; c.SendBase, c.SendEnd = 7, 6; return Record{Continuity: &c} },
			func(p []byte) { binary.BigEndian.PutUint64(p[9:17], 7); binary.BigEndian.PutUint64(p[17:25], 6) }},
		{"continuity-nonce", Record{Continuity: &continuity}, "native Continuity is invalid",
			func(r Record) Record { c := *r.Continuity; c.Nonce = [32]byte{}; return Record{Continuity: &c} },
			func(p []byte) { clear(p[33:65]) }},
		{"continuity-context", Record{Continuity: &continuity}, "native Continuity is invalid",
			func(r Record) Record { c := *r.Continuity; c.Context = [32]byte{}; return Record{Continuity: &c} },
			func(p []byte) { clear(p[65:97]) }},
		{"continuity-exporter", Record{Continuity: &continuity}, "native Continuity is invalid",
			func(r Record) Record {
				c := *r.Continuity
				c.ExporterCommitment = [32]byte{}
				return Record{Continuity: &c}
			},
			func(p []byte) { clear(p[97:129]) }},
		{"continuity-mac", Record{Continuity: &continuity}, "native Continuity is invalid",
			func(r Record) Record { c := *r.Continuity; c.MAC = [32]byte{}; return Record{Continuity: &c} },
			func(p []byte) { clear(p[129:161]) }},
	}
	payloadAt := len(connectionPrefix) + 2 + commonHeaderSize
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := Write(io.Discard, tc.mutateRecord(tc.base)); err == nil || err.Error() != tc.message {
				t.Fatalf("encode refusal = %v, want exactly %q", err, tc.message)
			}
			var buf bytes.Buffer
			if err := Write(&buf, tc.base); err != nil {
				t.Fatal(err)
			}
			mutated := append([]byte(nil), buf.Bytes()...)
			tc.mutatePayload(mutated[payloadAt:])
			_, err := Read(bytes.NewReader(mutated))
			if !errors.Is(err, ErrInvalidRecord) || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("decode refusal = %v, want %q wrapped in ErrInvalidRecord", err, tc.message)
			}
		})
	}
}

func TestBorrowedDataEnvelopeIsCanonicalAtOriginalLimits(t *testing.T) {
	for _, limit := range []int{MaximumDataBytes, MaximumDataBytes - 257, MaximumContinuousDataBytes} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			var envelope []byte
			for _, size := range []int{limit, 13} {
				payload := make([]byte, size)
				for i := range payload {
					payload[i] = byte(i*19 + 7)
				}
				record := Record{Data: &Data{7, 18, payload}}
				data := binary.BigEndian.AppendUint16(independentOffsets(7, 18), uint16(size))
				want := independentEnvelope(4, append(data, payload...))
				var physical bytes.Buffer
				old := envelope
				if err := WriteDataRecord(&physical, record, limit, &envelope); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(physical.Bytes(), want) || len(envelope) != limit+DataEnvelopeOverhead ||
					cap(envelope) != limit+DataEnvelopeOverhead || len(old) != 0 && &envelope[0] != &old[0] {
					t.Fatal("borrowed envelope changed canonical bytes, capacity or reuse")
				}
			}
		})
	}

	var envelope []byte
	output := &shortRecordWriter{}
	valid := Record{Data: &Data{1, 9, []byte{3}}}
	for _, invalid := range []struct {
		record Record
		limit  int
	}{
		{Record{Data: &Data{1, 0, nil}}, MaximumDataBytes},
		{Record{Data: valid.Data, Terminal: &Terminal{1, 10}}, MaximumDataBytes},
		{Record{Data: &Data{1, 0, []byte{1, 2}}}, 1},
		{valid, 0},
		{valid, MaximumContinuousDataBytes + 1},
	} {
		if err := WriteDataRecord(output, invalid.record, invalid.limit, &envelope); err == nil {
			t.Fatal("invalid borrowed record accepted")
		}
	}
	if envelope != nil || output.calls != 0 {
		t.Fatal("invalid Data allocated or reached physical Write")
	}
	if err := WriteDataRecord(output, valid, MaximumDataBytes, &envelope); err != io.ErrShortWrite || output.calls != 1 {
		t.Fatal("short borrowed record write changed outcome", err)
	}
}

func TestBorrowedStreamBodyBounds(t *testing.T) {
	for _, continuous := range []bool{false, true} {
		limit := MaximumDataBytes
		if continuous {
			limit = MaximumContinuousDataBytes
		}
		header := []byte(connectionPrefix + "\x00\x00")
		binary.BigEndian.PutUint16(header[len(connectionPrefix):], uint16(dataHeaderSize+limit+1))
		for _, tc := range []struct {
			input []byte
			want  error
		}{
			{header[:len(header)-1], io.ErrUnexpectedEOF},
			{header, ErrInvalidRecord},
			{make([]byte, len(header)), ErrInvalidRecord},
		} {
			var scratch []byte
			if _, err := ReadBorrowedStream(bytes.NewReader(tc.input), &scratch, continuous); !errors.Is(err, tc.want) || scratch != nil {
				t.Fatal("invalid header allocated body or changed failure", limit, err, len(scratch))
			}
		}
		var encoded bytes.Buffer
		ack := &Acknowledgement{AttachmentGeneration: 1}
		if err := Write(&encoded, Record{Acknowledgement: ack}); err != nil {
			t.Fatal(err)
		}
		var scratch []byte
		got, err := ReadBorrowedStream(bytes.NewReader(encoded.Bytes()), &scratch, continuous)
		if err != nil || got.Acknowledgement == nil || *got.Acknowledgement != *ack || cap(scratch) != 57 {
			t.Fatal("unexpected ACK or scratch", limit, err, cap(scratch))
		}
		frame := encoded.Bytes()
		if _, err := ReadBorrowedStream(bytes.NewReader(frame[:len(frame)-1]), &scratch, continuous); !errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, ErrInvalidRecord) {
			t.Fatal("truncated ACK misclassified", err)
		}
		frame[len(header)+2] = 0
		if _, err := ReadBorrowedStream(bytes.NewReader(frame), &scratch, continuous); !errors.Is(err, ErrInvalidRecord) {
			t.Fatal("unknown kind accepted", err)
		}
	}
}

func independentServiceTurn(kind, sender byte) []byte {
	body := []byte{sender}
	for _, n := range []uint64{3, 2, 10, 1900000900, 1900000595} {
		body = binary.BigEndian.AppendUint64(body, n)
	}
	for _, b := range []byte{1, 2, 3, 4} {
		body = append(body, bytes.Repeat([]byte{b}, 32)...)
	}
	return independentEnvelope(kind, body)
}

func TestContinuationIndependentVectors(t *testing.T) {
	for _, pair := range [][2]byte{{8, 2}, {9, 1}, {9, 2}} {
		raw := independentServiceTurn(pair[0], pair[1])
		v := Continuation{Sender: Role(pair[1]), Generation: 3, Sequence: 2, Revision: 10, Until: 1900000900, Recovery: 1900000595}
		for i, p := range []*[32]byte{&v.Logical, &v.Attachment, &v.Publication, &v.Previous} {
			copy(p[:], bytes.Repeat([]byte{byte(i + 1)}, 32))
		}
		r := Record{Offer: &v}
		if pair[0] == 9 {
			r = Record{Receipt: &v}
		}
		var out bytes.Buffer
		if err := WriteContinuousRecord(&out, r); err != nil || !bytes.Equal(out.Bytes(), raw) {
			t.Fatal(pair, err)
		}
		got, err := ReadContinuousStream(&out)
		if err != nil || !reflect.DeepEqual(got, StreamRecord{Offer: r.Offer, Receipt: r.Receipt}) {
			t.Fatal(pair, err)
		}
		if _, err := Read(bytes.NewReader(raw)); !errors.Is(err, ErrInvalidRecord) {
			t.Fatal("initial", pair, err)
		}
		if _, err := ReadStream(bytes.NewReader(raw)); !errors.Is(err, ErrInvalidRecord) {
			t.Fatal("qualification", pair, err)
		}
		if Write(&out, r) == nil || WriteContinuousRecord(&out, Record{Receipt: &v, Offer: &v}) == nil || out.Len() != 0 {
			t.Fatal("invalid output")
		}
		if pair == [2]byte{9, 2} {
			if d, err := v.ReceiptCommitment(); err != nil || d != sha256.Sum256(raw) {
				t.Fatal("predecessor", err)
			}
		}
		for _, at := range []int{0, 1, 9, 17, 25, 33, 41, 73, 105, 137} {
			bad := bytes.Clone(raw)
			n := 8
			if at == 0 {
				n = 1
			} else if at >= 41 {
				n = 32
			}
			clear(bad[len(bad)-169+at : len(bad)-169+at+n])
			if _, err := ReadContinuousStream(bytes.NewReader(bad)); !errors.Is(err, ErrInvalidRecord) {
				t.Fatal("missing field", at)
			}
		}
	}
	for _, pair := range [][2]byte{{7, 2}, {8, 1}, {9, 3}, {10, 2}} {
		if _, err := ReadContinuousStream(bytes.NewReader(independentServiceTurn(pair[0], pair[1]))); !errors.Is(err, ErrInvalidRecord) {
			t.Fatal("wrong kind or role", pair)
		}
	}
}
