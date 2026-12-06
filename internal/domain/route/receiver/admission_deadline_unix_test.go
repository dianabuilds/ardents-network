//go:build linux || darwin

package receiver

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// Observe the absolute deadline at each physical read and write. Time spent
// receiving a record is visible to the next stage in the synctest clock.
type admissionDeadlineConn struct {
	*lifecycleConn
	input         bytes.Buffer
	readEnd       time.Time
	reads, writes []time.Time
}

func (c *admissionDeadlineConn) SetDeadline(end time.Time) error {
	c.readEnd, c.writeEnd = end, end
	return nil
}

func (c *admissionDeadlineConn) SetReadDeadline(end time.Time) error {
	c.readEnd = end
	return nil
}

func (c *admissionDeadlineConn) Read(p []byte) (int, error) {
	c.reads = append(c.reads, c.readEnd)
	time.Sleep(250 * time.Millisecond)
	return c.input.Read(p)
}

func (c *admissionDeadlineConn) Write(p []byte) (int, error) {
	c.writes = append(c.writes, c.writeEnd)
	return c.lifecycleConn.Write(p)
}

// Return the exporter context as a fixture binding to check that the original
// HELLO reaches Admission. The real Carrier scenarios exercise negotiated TLS.
func (*admissionDeadlineConn) RoleTLSExporter() (transport.ClosedTLSExporter, error) {
	return func(_ string, digest []byte, _ int) ([]byte, error) { return bytes.Clone(digest), nil }, nil
}

func pendingRole(t *testing.T, purpose ardp.Purpose, roleEnd time.Time) (*Receiver, *admissionDeadlineConn, ardp.Hello) {
	t.Helper()
	now := time.Now()
	v := descriptorOuterView(t, now, "")
	id := byte(3) // forwarding Interior
	if purpose == ardp.PurposeIssuer {
		id = 2
	}
	duty, err := v.RetainDuty([32]byte{id}, now)
	if err != nil {
		t.Fatal(err)
	}
	a := role.Authority{Profile: v.ProfileBinding(), Duty: duty, Current: func() (network.RuntimeView, error) { return v, nil }}
	h, err := a.FreshHello(roleEnd.UTC(), purpose, false)
	if err != nil {
		t.Fatal(err)
	}
	c := &admissionDeadlineConn{lifecycleConn: newLifecycleConn(false)}
	body, err := ardp.EncodeHello(h)
	if err != nil {
		t.Fatal(err)
	}
	frames := []ardp.Frame{{Kind: ardp.KindHello, Body: body}}
	if purpose == ardp.PurposeForwarding {
		frames = append(frames, ardp.ForwardingCredit(0))
	}
	class, err := role.AdmissionClass(purpose)
	if err != nil {
		t.Fatal(err)
	}
	token := make([]byte, 355)
	token[0] = byte(class)
	frames = append(frames, ardp.Frame{Kind: ardp.KindAdmit, Body: token})
	for _, f := range frames {
		if err := ardp.WriteFrame(&c.input, f); err != nil {
			t.Fatal(err)
		}
	}
	r := &Receiver{config: ReceiverConfig{Authority: a}, queues: framing.NewBudget(4 << 20)}
	return r, c, h
}

func TestReceivingAdmissionDeadline(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		caller, lane, lease  time.Duration
		helloEnd, pendingEnd time.Duration
	}{
		{"local", 60, 0, 30, 10, 10},
		{"caller", 7, 0, 30, 7, 7},
		{"pending lane", 60, 6, 30, 6, 6},
		{"verified HELLO", 60, 0, 5, 10, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				now := time.Now()
				ctx, cancel := context.WithDeadline(t.Context(), now.Add(tc.caller*time.Second))
				defer cancel()
				r, conn, h := pendingRole(t, ardp.PurposeForwarding, now.Add(tc.lease*time.Second))
				var outer *framing.Lane
				var opened *ardp.Open
				if tc.lane != 0 {
					parent, l, err := framing.PrepareJoined(ctx, newLifecycleConn(false), now.Add(tc.lane*time.Second), 1<<20, nil, r.queues)
					if err != nil {
						t.Fatal(err)
					}
					defer parent.Close()
					outer = l
					opened = &ardp.Open{RecipientNodeID: h.RecipientNodeID, RecipientDutyGeneration: h.RecipientDutyGeneration, Purpose: uint8(h.Purpose), Deadline: h.Deadline}
				}
				stop := errors.New("observed admission")
				wantBinding, err := role.Binding(conn, h)
				if err != nil {
					t.Fatal(err)
				}
				pendingEnd := now.Add(tc.pendingEnd * time.Second)
				r.config.Admit = func(wait context.Context, c Channel, _ []byte) (receiving.Grant, error) {
					if end, ok := wait.Deadline(); !ok || !end.Equal(pendingEnd) || c.Hello != h || c.Binding != wantBinding {
						t.Errorf("Admission got deadline %v, want %v and original HELLO/exporter", end, pendingEnd)
					}
					return receiving.Grant{}, stop
				}
				if err := r.serveRole(ctx, conn, outer, opened, nil); !errors.Is(err, stop) {
					t.Fatal(err)
				}
				if len(conn.reads) != 6 || len(conn.writes) != 1 {
					t.Fatalf("expected HELLO, offer, echo and ADMIT, got %d reads and %d writes", len(conn.reads), len(conn.writes))
				}
				for i, got := range conn.reads {
					want := pendingEnd
					if i < 2 { // HELLO header and body precede its validation.
						want = now.Add(tc.helloEnd * time.Second)
					}
					if !got.Equal(want) {
						t.Errorf("read %d deadline %v, want %v", i, got, want)
					}
				}
				if !conn.writes[0].Equal(pendingEnd) {
					t.Errorf("credit echo deadline %v, want %v", conn.writes[0], pendingEnd)
				}
			})
		})
	}
}

func TestReceivingAdmissionExpiresDuringObservation(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		beforeEcho            bool
		wantReads, wantWrites int
	}{
		{"after offer", true, 4, 0},
		{"before Admission", false, 6, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				now := time.Now()
				r, conn, _ := pendingRole(t, ardp.PurposeForwarding, now.Add(time.Minute))
				current := r.config.Authority.Current
				r.config.Authority.Current = func() (network.RuntimeView, error) {
					if tc.beforeEcho && len(conn.reads) == 4 || !tc.beforeEcho && conn.input.Len() == 0 {
						time.Sleep(time.Until(now.Add(11 * time.Second)))
					}
					return current()
				}
				r.config.Admit = func(context.Context, Channel, []byte) (receiving.Grant, error) {
					t.Error("started Admission after wait expired")
					return receiving.Grant{}, errors.New("unexpected Admission")
				}
				err := r.serveRole(t.Context(), conn, nil, nil, nil)
				if !errors.Is(err, context.DeadlineExceeded) || len(conn.reads) != tc.wantReads || len(conn.writes) != tc.wantWrites {
					t.Fatalf("late observation: reads %d, writes %d, error %v", len(conn.reads), len(conn.writes), err)
				}
			})
		})
	}
}

func TestReceivingIssuerSlotUsesOriginalAdmissionDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		r, conn, _ := pendingRole(t, ardp.PurposeIssuer, now.Add(time.Minute))
		r.issuerWork, r.issuerWaiting = make(chan struct{}, 1), make(chan struct{}, 1)
		r.config.Issue = func(context.Context, []byte, bool) ([]byte, error) { return nil, errors.New("unexpected issuance") }
		release, err := r.holdIssuer(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		err = r.serveRole(t.Context(), conn, nil, nil, nil)
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(now) != 10*time.Second || len(r.issuerWaiting) != 0 {
			t.Fatal("issuer slot wait", time.Since(now), err)
		}
	})
}
