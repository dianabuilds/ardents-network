package channel

import (
	"bytes"
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// Real OPEN and BYTES frames share one physical reader and writer. The small
// setup reserve makes its exhaustion observable independently of file size.
func TestNodeCarrierOnlyAdmittedLaneOutlivesSetupReserve(t *testing.T) {
	for _, mode := range []string{"role", "pending", "bootstrap", "admitted"} {
		t.Run(mode, func(t *testing.T) {
			local, peer := net.Pipe()
			end := time.Now().Add(5 * time.Second).Truncate(time.Second)
			if err := peer.SetDeadline(end); err != nil {
				t.Fatal(err)
			}
			ready := make(chan error, 1)
			release := make(chan struct{})
			payload := bytes.Repeat([]byte{0x5c}, 1024)
			handlers := Handlers{Open: func(ctx context.Context, l *Lane, _ []byte) error {
				if err := l.BeginRole(); err != nil {
					ready <- err
					return err
				}
				var err error
				switch mode {
				case "admitted", "role":
					err = l.Admit(end)
				case "bootstrap":
					err = l.ActivateBootstrap(end)
				}
				ready <- err
				if err != nil {
					return err
				}
				received := make([]byte, len(payload))
				if _, err := io.ReadFull(l, received); err != nil {
					return err
				}
				if _, err := l.Write(received); err != nil {
					return err
				}
				select {
				case <-release:
				case <-ctx.Done():
				}
				return nil
			}}
			const reserve = 512
			var s *Session
			if mode == "role" {
				s = Prepare(t.Context(), local, end, reserve, nil, true, NewBudget(4<<20), handlers)
			} else {
				s = PrepareNodeCarrier(t.Context(), local, transport.ClosedCarrierTCP, end, nil, true, NewBudget(4<<20), handlers)
				s.limit = reserve
			}
			s.Start()
			defer func() { close(release); _ = peer.Close(); _ = s.Close() }()
			opened := ardp.Open{RecipientNodeID: [32]byte{1}, RecipientDutyGeneration: 1, Purpose: 7, Deadline: end}
			if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindOpen, Lane: 1, Body: ardp.EncodeOpen(opened, true)}); err != nil {
				t.Fatal(err)
			}
			if err := <-ready; err != nil {
				t.Fatal(err)
			}
			if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: payload}); err != nil {
				t.Fatal(err)
			}
			echo, err := ardp.ReadFrame(peer)
			if mode != "admitted" {
				if err == nil || !errorsIsByteExhaustion(s) {
					t.Fatalf("unfunded traffic reached physical output or failed for another reason: frame=%v err=%v", echo.Kind, err)
				}
				return
			}
			if err != nil || echo.Kind != ardp.KindBytes || !bytes.Equal(echo.Body, payload) {
				t.Fatalf("admitted bytes failed to round trip: frame=%v err=%v", echo.Kind, err)
			}
		})
	}
}

func errorsIsByteExhaustion(s *Session) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failure != nil && s.failure.Error() == "route byte allowance exhausted"
}

func TestNodeCarrierAdmissionTransfersOnlyOriginalLaneSetup(t *testing.T) {
	s := PrepareNodeCarrier(t.Context(), newLifecycleConn(false), transport.ClosedCarrierTCP, time.Now().Add(time.Minute), nil, false, NewBudget(4<<20), Handlers{})
	defer s.Close()
	forward := func() *Lane {
		t.Helper()
		opened := ardp.Open{RecipientNodeID: [32]byte{1}, RecipientDutyGeneration: 1, Purpose: 7, Deadline: time.Now().Add(20 * time.Second).Truncate(time.Second)}
		l, err := s.Open(t.Context(), t.Context(), ardp.EncodeOpen(opened, true))
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	other, paid := forward(), forward()
	if _, err := other.Write([]byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	want := uint64(16 + 50 + 16 + 3)
	for range 2 {
		if err := paid.Admit(paid.Deadline()); err != nil {
			t.Fatal(err)
		}
		if _, err := paid.Write([]byte{4, 5, 6}); err != nil {
			t.Fatal(err)
		}
		if s.used != want {
			t.Fatalf("other lane's setup changed: got %d want %d", s.used, want)
		}
	}
}
