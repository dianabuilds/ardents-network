//go:build join_limits && (darwin || linux)

package receiver

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/join/pairing"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// Failure injection at the adapter boundary. Zero reported bytes alone
// cannot distinguish a refused native write from an ambiguous failure.
type failedInitialOutput struct {
	net.Conn
	release <-chan struct{}
	cause   error
}

func (c failedInitialOutput) Write([]byte) (int, error) {
	<-c.release
	return 0, c.cause
}

func TestJoinLimitInitialWriteEvidence(t *testing.T) {
	for failed := range 2 {
		for _, proven := range []bool{false, true} {
			t.Run(fmt.Sprint(failed, proven), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					q := framing.NewBudget(262208)
					record := make(chan error, 1)
					o := pairing.NewPairing(func(err error) { record <- err })
					release := make(chan struct{})
					cause := net.ErrClosed
					if proven {
						cause = transport.MarkUnstartedWrite(cause)
					}
					var peers [2]net.Conn
					type outcome struct {
						pairing.InitialReceipt
						err error
					}
					var done [2]chan outcome
					for i := range peers {
						capacity, err := pairing.ReserveInitialCapacity(q, 32<<20)
						if err != nil {
							t.Fatal(err)
						}
						local, remote := net.Pipe()
						peers[i] = remote
						defer remote.Close()
						if i == failed {
							local = failedInitialOutput{local, release, cause}
						}
						done[i] = make(chan outcome, 1)
						go func() {
							h := ardp.Hello{ProfileDigest: [32]byte{3}, Purpose: ardp.PurposeDataJoin, Deadline: time.Now().Add(time.Minute)}
							r, err := o.ServeInitial(t.Context(), local, h, 610937, func() error { return nil }, capacity, nil)
							capacity.Release()
							done[i] <- outcome{r, err}
						}()
						body := make([]byte, 4096)
						body[0], body[1], body[33], body[65], body[66], body[106] = 5, byte(i+1), 4, byte(i+1), 5, 3
						binary.BigEndian.PutUint64(body[98:], uint64(time.Now().Unix()+10))
						binary.BigEndian.PutUint64(body[107:], 262144)
						binary.BigEndian.PutUint64(body[115:], 262144)
						if err := ardp.WriteFrame(remote, ardp.Frame{Kind: ardp.KindOperation, Lane: 1, Body: body}); err != nil {
							t.Fatal(err)
						}
					}
					f, err := ardp.ReadFrame(peers[1-failed])
					synctest.Wait()
					close(release)
					if err != nil || f.Kind != ardp.KindResult || f.Body[32] != 0 {
						t.Fatal("first success missing", err)
					}
					for i, ch := range done {
						got := <-ch
						want := uint64(21129)
						if proven && i == failed {
							want = 4729
						}
						if !errors.Is(got.err, net.ErrClosed) || got.Paired || got.Charged != want {
							t.Fatal("incorrect joined result", i, got)
						}
					}
					if physical := <-record; (physical == nil) != proven {
						t.Fatal("lost output provenance", physical)
					}
					assertRetainedBudget(t, q, 262208, 0, 0)
				})
			})
		}
	}
}
