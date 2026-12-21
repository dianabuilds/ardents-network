//go:build join_limits

package channel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

func editionOpenBody(t *testing.T, end time.Time, node bool, restriction ardp.ChildRestriction, purpose ardp.Purpose) []byte {
	t.Helper()
	opened := ardp.Open{RecipientNodeID: [32]byte{1}, RecipientDutyGeneration: 1, Purpose: uint8(purpose), Deadline: end}
	if !node {
		return ardp.EncodeOpen(opened, false)
	}
	body, err := ardp.EncodeNodeOpen(ardp.NodeOpen{Recipient: opened, Restriction: restriction})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func editionInputFrame(t *testing.T, kind uint8, lane uint32, body []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := ardp.WriteFrame(&out, ardp.Frame{Kind: kind, Lane: lane, Body: body}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func editionPhysicalOutput(c *lifecycleConn) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.output...)
}

func editionUsed(s *Session) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.used
}

// The Node Carrier setup reserve is charged both exchange frames (40 B).
// A 50-byte Node OPEN transfers only its own lane setup to the role, while a
// 49-byte Endpoint envelope is refused before allocation or output.
func TestJoinLimitNodeCarrierSetupChargeAndOutgoingEnvelopes(t *testing.T) {
	physical := newLifecycleConn(false)
	end := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
	s := PrepareNodeCarrier(t.Context(), physical, end, nil, false, NewBudget(1<<20), Handlers{})
	defer func() {
		_ = s.Close()
		_ = physical.Close()
	}()
	const setup = uint64(40)
	if nodeCarrierSetup := setup; nodeCarrierSetup != uint64(2*(ardp.HeaderSize+4)) {
		t.Fatal("setup exchange size changed")
	}
	s.ChargeCarrierSetup(setup)
	if used := editionUsed(s); used != setup {
		t.Fatalf("setup charge = %d", used)
	}
	if _, err := s.Open(t.Context(), t.Context(), editionOpenBody(t, end, false, ardp.OrdinaryChild, ardp.PurposeForwarding)); err == nil {
		t.Fatal("isolated S Node Carrier accepted Endpoint OPEN")
	}
	if used := editionUsed(s); used != setup || len(editionPhysicalOutput(physical)) != 0 {
		t.Fatal("refused Endpoint OPEN charged or emitted output", used, editionPhysicalOutput(physical))
	}
	lane, err := s.Open(t.Context(), t.Context(), editionOpenBody(t, end, true, ardp.OrdinaryChild, ardp.PurposeForwarding))
	if err != nil {
		t.Fatal(err)
	}
	const openWire = uint64(ardp.HeaderSize + 50)
	if used := editionUsed(s); used != setup+openWire {
		t.Fatalf("charged OPEN = %d, want %d", used, setup+openWire)
	}
	frame, err := ardp.ReadFrame(bytes.NewReader(editionPhysicalOutput(physical)))
	if err != nil || frame.Kind != ardp.KindOpen || frame.Lane != 1 || len(frame.Body) != 50 || frame.Body[49] != byte(ardp.OrdinaryChild) {
		t.Fatalf("Node OPEN wire = %+v, %v", frame, err)
	}
	if err := lane.Admit(lane.Deadline()); err != nil {
		t.Fatal(err)
	}
	if used := editionUsed(s); used != setup {
		t.Fatalf("admitted lane removed Carrier setup charge: %d", used)
	}
	second, err := s.Open(t.Context(), t.Context(), editionOpenBody(t, end, true, ardp.IssuerBootstrapChild, ardp.PurposeIssuer))
	if err != nil {
		t.Fatal(err)
	}
	_ = second
	frames := bytes.NewReader(editionPhysicalOutput(physical))
	if _, err := ardp.ReadFrame(frames); err != nil {
		t.Fatal(err)
	}
	restricted, err := ardp.ReadFrame(frames)
	if err != nil || restricted.Kind != ardp.KindOpen || len(restricted.Body) != 50 || restricted.Body[49] != byte(ardp.IssuerBootstrapChild) {
		t.Fatalf("restricted Node OPEN = %+v, %v", restricted, err)
	}
}

// Every incoming OPEN on the authenticated Node Carrier uses exactly the
// 50-byte Node envelope: 49 bytes and unknown restrictions retire the Carrier
// before child allocation, while ordinary and restricted children open as
// separate lanes on the same checked Carrier.
func TestJoinLimitNodeCarrierIncomingOpenEnvelopes(t *testing.T) {
	end := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{"endpoint-49", editionOpenBody(t, end, false, ardp.OrdinaryChild, ardp.PurposeForwarding)},
		{"unknown-restriction", append(editionOpenBody(t, end, true, ardp.OrdinaryChild, ardp.PurposeForwarding)[:49], 2)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			physical := newLifecycleConn(false)
			physical.input = bytes.NewReader(editionInputFrame(t, ardp.KindOpen, 1, tc.body))
			called := make(chan struct{}, 1)
			s := PrepareNodeCarrier(t.Context(), physical, end, nil, false, NewBudget(1<<20), Handlers{
				Open: func(context.Context, *Lane, []byte) error { called <- struct{}{}; return nil },
			})
			s.Start()
			select {
			case <-s.Done():
			case <-time.After(time.Second):
				t.Fatal("invalid Node OPEN did not retire the Carrier")
			}
			select {
			case <-called:
				t.Fatal("invalid Node OPEN reached child allocation")
			default:
			}
			_ = s.Close()
			_ = physical.Close()
		})
	}

	physical := newLifecycleConn(false)
	var input bytes.Buffer
	if err := ardp.WriteFrame(&input, ardp.Frame{Kind: ardp.KindOpen, Lane: 1, Body: editionOpenBody(t, end, true, ardp.OrdinaryChild, ardp.PurposeForwarding)}); err != nil {
		t.Fatal(err)
	}
	if err := ardp.WriteFrame(&input, ardp.Frame{Kind: ardp.KindOpen, Lane: 3, Body: editionOpenBody(t, end, true, ardp.IssuerBootstrapChild, ardp.PurposeIssuer)}); err != nil {
		t.Fatal(err)
	}
	physical.input = bytes.NewReader(input.Bytes())
	type opened struct {
		lane uint32
		body []byte
	}
	got := make(chan opened, 2)
	release := make(chan struct{})
	s := PrepareNodeCarrier(t.Context(), physical, end, nil, true, NewBudget(1<<20), Handlers{
		Open: func(ctx context.Context, l *Lane, body []byte) error {
			got <- opened{l.id, append([]byte(nil), body...)}
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
	s.Start()
	var seen [2]opened
	for i := range seen {
		select {
		case seen[i] = <-got:
		case <-time.After(time.Second):
			t.Fatal("ordinary/restricted sibling OPEN not observed")
		}
	}
	want := map[uint32]ardp.ChildRestriction{1: ardp.OrdinaryChild, 3: ardp.IssuerBootstrapChild}
	if seen[0].lane == seen[1].lane || len(seen[0].body) != 50 || len(seen[1].body) != 50 {
		t.Fatal("mixed children did not remain separate exact lanes", seen)
	}
	for _, got := range seen {
		if restriction, ok := want[got.lane]; !ok || got.body[49] != byte(restriction) {
			t.Fatalf("mixed child lane %d carried restriction %d", got.lane, got.body[49])
		}
	}
	close(release)
	_ = s.Close()
	_ = physical.Close()
}

// After the edition echo the authenticated Carrier may carry OPEN and its
// bounded initial handshake bytes in one physical flight.
func TestJoinLimitNodeCarrierPipelinedInitialFlight(t *testing.T) {
	physical := newLifecycleConn(false)
	end := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
	var input bytes.Buffer
	if err := ardp.WriteFrame(&input, ardp.Frame{Kind: ardp.KindOpen, Lane: 1, Body: editionOpenBody(t, end, true, ardp.OrdinaryChild, ardp.PurposeForwarding)}); err != nil {
		t.Fatal(err)
	}
	handshake := []byte("tls!")
	if err := ardp.WriteFrame(&input, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: handshake}); err != nil {
		t.Fatal(err)
	}
	physical.input = bytes.NewReader(input.Bytes())
	received := make(chan []byte, 1)
	openErr := make(chan error, 1)
	s := PrepareNodeCarrier(t.Context(), physical, end, nil, true, NewBudget(1<<20), Handlers{
		Open: func(ctx context.Context, l *Lane, body []byte) error {
			if len(body) != 50 || body[49] != byte(ardp.OrdinaryChild) {
				openErr <- errors.New("pipelined OPEN envelope changed")
				return errors.New("pipelined OPEN envelope changed")
			}
			buf := make([]byte, len(handshake))
			_, err := io.ReadFull(l, buf)
			received <- buf
			openErr <- err
			return err
		},
	})
	s.Start()
	select {
	case got := <-received:
		if !bytes.Equal(got, handshake) {
			t.Fatalf("pipelined initial bytes = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("OPEN and initial handshake were not processed in one flight")
	}
	if err := <-openErr; err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	_ = physical.Close()
}
