package recordio

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

type initialFlightTransport struct {
	*bytes.Reader
	reads, chunk int
	failure      error
}

func (r *initialFlightTransport) Read(body []byte) (int, error) {
	r.reads++
	if r.chunk > 0 && len(body) > r.chunk {
		body = body[:r.chunk]
	}
	n, err := r.Reader.Read(body)
	return n, errors.Join(err, r.failure)
}

// These are grammar-only flights, not authenticated Instance/Connection facts.
// The real production reader must not consume the following stream's bytes.
func TestInitialFlightReaderPreservesFollowingApplicationBytes(t *testing.T) {
	for _, response := range []bool{false, true} {
		first := wire.Record{Challenge: &wire.Challenge{Network: [32]byte{1}, Target: [32]byte{2},
			InstanceGeneration: 1, Context: [32]byte{3}, Nonce: [32]byte{4}}}
		role, size, independentSize := wire.RoleInitiator, wire.InitialRequestBytes, 443
		newReader := NewInitialRequestReader
		if response {
			first = wire.Record{Proof: &wire.Proof{ChallengeDigest: [32]byte{1}, Signature: [64]byte{2}}}
			role, size, independentSize = wire.RolePublisher, wire.InitialResponseBytes, 403
			newReader = NewInitialResponseReader
		}
		continuity, err := wire.NewContinuity([32]byte{1}, role, 1, 0, 0, 0, [32]byte{2}, [32]byte{3})
		if err != nil {
			t.Fatal(err)
		}
		var flight bytes.Buffer
		if err := wire.Write(&flight, first); err != nil {
			t.Fatal(err)
		}
		if err := wire.Write(&flight, wire.Record{Continuity: &continuity}); err != nil {
			t.Fatal(err)
		}
		if size != independentSize || flight.Len() != independentSize {
			t.Fatal("fixed v3 flight length changed", response, size, flight.Len())
		}
		for _, chunk := range []int{0, 7} {
			tail := []byte("following Application record")
			transport := &initialFlightTransport{Reader: bytes.NewReader(append(append([]byte(nil), flight.Bytes()...), tail...)), chunk: chunk}
			reader := newReader(transport)
			got, err := reader.ReadRecord()
			if err != nil || response && got.Proof == nil || !response && got.Challenge == nil {
				t.Fatal("first record differs", err)
			}
			got, err = reader.ReadRecord()
			if err != nil || got.Continuity == nil || *got.Continuity != continuity {
				t.Fatal("second record differs", err)
			}
			if chunk == 0 && transport.reads != 1 {
				t.Fatal("coalesced flight repeated transport observation", transport.reads)
			}
			if transport.Len() != len(tail) {
				t.Fatal("authentication consumed following Application bytes")
			}
			if _, err := reader.buffered.ReadByte(); !errors.Is(err, io.EOF) || transport.Len() != len(tail) {
				t.Fatal("flight limit allowed later bytes", err)
			}
		}
		truncated := newReader(bytes.NewReader(flight.Bytes()[:flight.Len()-1]))
		if _, err := truncated.ReadRecord(); err != nil {
			t.Fatal(err)
		}
		if _, err := truncated.ReadRecord(); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatal("truncated coalesced flight was not refused", err)
		}
		failure := errors.New("original transport refused with a complete flight")
		failed := newReader(&initialFlightTransport{Reader: bytes.NewReader(flight.Bytes()), failure: failure})
		if record, err := failed.ReadRecord(); !errors.Is(err, failure) || record.Challenge != nil || record.Proof != nil {
			t.Fatal("buffering hid the failed original read", err)
		}
	}
}

// One grammar-only record per replacement read site: the Reader reads its
// peer Publisher Continuity, the Publisher reads its peer Initiator Continuity
// and then the installation ACK. A complete record accompanied by an original
// read failure must stay refused, and the next stage keeps its own bytes.
func TestSingleRecordRetainsOriginalReadFailureAndFollowingBytes(t *testing.T) {
	readerPeer, err := wire.NewContinuity([32]byte{1}, wire.RolePublisher, 2, 0, 0, 0, [32]byte{2}, [32]byte{3})
	if err != nil {
		t.Fatal(err)
	}
	publisherPeer, err := wire.NewContinuity([32]byte{1}, wire.RoleInitiator, 2, 0, 0, 0, [32]byte{2}, [32]byte{3})
	if err != nil {
		t.Fatal(err)
	}
	for _, site := range []struct {
		name    string
		record  wire.Record
		payload int
	}{
		{"Reader peer Continuity", wire.Record{Continuity: &readerPeer}, 1 + 8*4 + 32*4},
		{"Publisher peer Continuity", wire.Record{Continuity: &publisherPeer}, 1 + 8*4 + 32*4},
		{"Publisher installation ACK", wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: 2, Offset: 5}}, testOrdinaryAckPayload},
	} {
		var encoded bytes.Buffer
		if err := wire.Write(&encoded, site.record); err != nil {
			t.Fatal(err)
		}
		payload := encoded.Bytes()
		tail := []byte("following record")
		data := append(bytes.Clone(payload), tail...)
		cause := errors.New("original read with bytes")
		for _, test := range []struct {
			name    string
			failure error
			limit   int
		}{
			{name: "clean"},
			{name: "complete body with error", failure: cause, limit: len(payload)},
			{name: "complete header with error", failure: cause, limit: len(payload) - site.payload - 4 - len(wire.Profile)},
		} {
			t.Run(site.name+"/"+test.name, func(t *testing.T) {
				input := &singleRecordTransport{Reader: bytes.NewReader(data), failure: test.failure, untilFailure: test.limit}
				record, err := ReadSingleRecord(input)
				consumed := len(payload)
				if test.failure != nil {
					consumed = test.limit
					if record != (wire.Record{}) || !errors.Is(err, cause) || errors.Is(err, wire.ErrInvalidRecord) {
						t.Fatalf("failed original read returned %+v, %v", record, err)
					}
				} else if err != nil || !reflect.DeepEqual(record, site.record) {
					t.Fatalf("clean record returned %+v, %v", record, err)
				}
				if input.Len() != len(data)-consumed {
					t.Fatalf("consumed %d bytes, want %d", len(data)-input.Len(), consumed)
				}
			})
		}
	}
}

type singleRecordTransport struct {
	*bytes.Reader
	failure      error
	untilFailure int
}

func (input *singleRecordTransport) Read(body []byte) (int, error) {
	n, err := input.Reader.Read(body)
	input.untilFailure -= n
	if input.untilFailure == 0 && input.failure != nil {
		return n, input.failure
	}
	return n, err
}
