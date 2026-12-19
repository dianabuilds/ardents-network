//go:build join_limits && (darwin || linux)

package receiver

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

// These are framing tests. The fixture supplies the OPEN and opaque
// bodies, not a credential, negotiated edition, TLS writer or paid pair.
func TestJoinLimitRelayTrace(t *testing.T) {
	for _, level := range []struct {
		purpose        ardp.Purpose
		overhead, wire int
	}{{ardp.PurposeDataJoin, 22, 262904}, {ardp.PurposeForwarding, 60, 263664}} {
		for _, split := range []int{0, 1, 15, 16} {
			t.Run(fmt.Sprintf("purpose%d/read%d", level.purpose, split), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					r := newRelayFixture(t, func(ctx context.Context, source, target *framing.Lane) error {
						if err := target.Admit(target.Deadline()); err != nil {
							return err
						}
						return relayLanes(ctx, source, target, nil)
					})
					r.openPurpose(t, 1, level.purpose)
					paid := 65 // incoming OPEN
					for _, reverse := range []bool{false, true} {
						from, to := r.upstream, r.downstream
						if reverse {
							from, to = to, from
						}
						join, wire, frames, pending := 0, 0, 0, 0
						for _, length := range []int{65536, 65536, 65536, 65472} {
							join += 16 + length
							for left := 16 + length; left > 0; {
								piece := min(left, 16256)
								left -= piece
								body := bytes.Repeat([]byte{byte(frames + 1)}, piece+level.overhead)
								raw, err := ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: body})
								if err != nil {
									t.Fatal(err)
								}
								for len(raw) > 0 {
									chunk := len(raw)
									if split == 1 || split > 1 && len(raw) == 16+len(body) {
										chunk = split
									}
									if n, err := from.Write(raw[:chunk]); err != nil || n != chunk {
										t.Fatal(n, err)
									}
									raw = raw[chunk:]
								}
								f, err := ardp.ReadFrame(to)
								if err != nil || f.Kind != ardp.KindBytes || f.Lane != 1 || !bytes.Equal(f.Body, body) {
									t.Fatalf("frame %d got %d bytes kind %d err %v", frames, len(f.Body), f.Kind, err)
								}
								frames++
								wire += 16 + len(f.Body)
								paid += 16 + len(f.Body)
								pending += len(body)
								if pending >= 32768 {
									wantRelayFrame(t, from, 1, ardp.KindCredit, binary.BigEndian.AppendUint32(nil, uint32(pending)))
									if !reverse {
										paid += 20
									}
									pending = 0
								}
								sendRelayFrame(t, to, 1, ardp.KindCredit, binary.BigEndian.AppendUint32(nil, uint32(len(body))))
								if reverse {
									paid += 20
								}
							}
						}
						synctest.Wait()
						remaining := uint64(1<<20 - paid)
						if join != 262144 || wire != level.wire || frames != 20 || !r.parent.HasRemaining(remaining) || r.parent.HasRemaining(remaining+1) || !r.carrier.HasRemaining(32<<20) {
							t.Fatalf("reverse %v JOIN %d wire %d frames %d parent incl controls %d", reverse, join, wire, frames, paid)
						}
					}
					sendRelayFrame(t, r.upstream, 1, ardp.KindEOF, nil)
					wantRelayFrame(t, r.downstream, 1, ardp.KindEOF, nil)
					sendRelayFrame(t, r.downstream, 1, ardp.KindEOF, nil)
					wantRelayFrame(t, r.upstream, 1, ardp.KindEOF, nil)
					wantRelayFrame(t, r.downstream, 1, ardp.KindClose, []byte{0})
					wantRelayFrame(t, r.upstream, 1, ardp.KindClose, []byte{0})
					if err := <-r.result; err != nil {
						t.Fatal(err)
					}
				})
			})
		}
	}
}

func TestJoinLimitRelayCreditAndCancel(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		for _, cancelCopy := range []bool{false, true} {
			synctest.Test(t, func(t *testing.T) {
				var stop context.CancelCauseFunc
				r := newRelayFixture(t, func(ctx context.Context, source, target *framing.Lane) error {
					if stop == nil {
						ctx, stop = context.WithCancelCause(ctx)
						defer stop(nil)
					}
					return relayLanes(ctx, source, target, nil)
				})
				r.open(t, 1)
				r.open(t, 3)
				from, to := r.upstream, r.downstream
				if reverse {
					from, to = to, from
				}
				for i := 0; i < 4; i++ {
					body := bytes.Repeat([]byte{byte(i)}, 16278)
					sendRelayFrame(t, from, 1, ardp.KindBytes, body)
					wantRelayFrame(t, to, 1, ardp.KindBytes, body)
					if i == 2 {
						wantRelayFrame(t, from, 1, ardp.KindCredit, binary.BigEndian.AppendUint32(nil, 3*16278))
					}
				}
				// Only 424 remain. A short stream write would emit a prefix.
				first := bytes.Repeat([]byte{7}, 425)
				sendRelayFrame(t, from, 1, ardp.KindBytes, first)
				synctest.Wait()
				for _, b := range []byte{8, 9, 10} {
					sendRelayFrame(t, from, 1, ardp.KindBytes, []byte{b})
				}
				synctest.Wait()
				sendRelayFrame(t, from, 3, ardp.KindBytes, []byte("other"))
				f, err := ardp.ReadFrame(to)
				if err != nil || f.Kind != ardp.KindBytes || f.Lane != 3 || string(f.Body) != "other" {
					t.Fatal("blocked sibling or split frame", f.Lane, len(f.Body), err)
				}
				cancelErr := errors.New("relay canceled")
				if !cancelCopy {
					sendRelayFrame(t, to, 1, ardp.KindCredit, []byte{0, 0, 0, 1})
					wantRelayFrame(t, to, 1, ardp.KindBytes, first)
					sendRelayFrame(t, to, 1, ardp.KindCredit, []byte{0, 0, 0, 3})
					for _, b := range []byte{8, 9, 10} {
						wantRelayFrame(t, to, 1, ardp.KindBytes, []byte{b})
					}
				}
				stop(cancelErr)
				wantRelayFrame(t, r.downstream, 1, ardp.KindClose, []byte{1})
				wantRelayFrame(t, r.upstream, 1, ardp.KindClose, []byte{1})
				if err := <-r.result; !errors.Is(err, cancelErr) {
					t.Fatal("lost cancellation", err)
				}
				r.finishSibling(t)
			})
		}
	}
}
