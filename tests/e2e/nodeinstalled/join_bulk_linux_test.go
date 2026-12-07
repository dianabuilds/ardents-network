//go:build linux && join_platform_native

package nodeinstalled_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
)

func TestInstalledJoinRefillAndReopen(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Fatal("installed JOIN requires a root driver on the disposable Ubuntu host")
	}
	for _, carrier := range []string{epoch.CarrierClosedTCP, epoch.CarrierClosedQUIC} {
		t.Run(carrier, func(t *testing.T) {
			stand := provisionJoinPlatformStandForCarrier(t, true, carrier, 2048)
			stand.workload.peerBudgetMiB = 2048
			start := func(phase string) installedInvocation {
				startJoinPlatformUnit(t)
				inv := observeInstalledInvocation(t, "ardents-join.service", "node.join")
				inv.waitListening(t, phase)
				return inv
			}
			original := start("bulk transfer")
			stand.workload.exerciseJoin(t, stand.program, stand.spendRoot, stand.nodeID, 3, func(streams [2]net.Conn) {
				pairedReserve := installedJoinReserve(t, stand)
				paired := installedSpends(t, stand.spendRoot)
				transferInstalledBody(t, streams)
				requireInstalledSpend(t, stand.spendRoot, paired)
				fullReserve := installedJoinReserve(t, stand)
				if pairedReserve == 0 || fullReserve <= pairedReserve {
					t.Errorf("installed reserve before/after body: %d/%d", pairedReserve, fullReserve)
				}
				for side, stream := range streams {
					processfixture.FinishJoinDirection(t, stream, streams[1-side])
				}
			})
			original.requireCurrent(t)
			end := time.Now().Add(5 * time.Second)
			for installedJoinReserve(t, stand) != 0 {
				if time.Now().After(end) {
					t.Fatal("installed JOIN retained a reservation after close")
				}
				time.Sleep(10 * time.Millisecond)
			}
			settled := installedSpends(t, stand.spendRoot)
			original.stop(t, "after refill")
			next := start("retained reopen")
			reopened := installedSpends(t, stand.spendRoot)
			reserve := installedJoinReserve(t, stand)
			t.Logf("InvocationID %s -> %s, reserve 0 -> %d bytes, Spend %d -> %d bytes, SHA-256 %x -> %x", original.id, next.id, reserve, len(settled), len(reopened), sha256.Sum256(settled), sha256.Sum256(reopened))
			if next.id == original.id || reserve != 0 || !bytes.Equal(settled, reopened) {
				t.Error("reopened JOIN invocation or accounting mismatch")
			}
			next.stop(t, "retained reopen")
		})
	}
}

func installedJoinReserve(t *testing.T, stand *joinPlatformStand) uint64 {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(stand.hostingRoot, "budget.json"))
	if err != nil {
		t.Fatal(err)
	}
	var journal struct {
		State  json.RawMessage
		SHA256 string
	}
	if err := json.Unmarshal(raw, &journal); err != nil || fmt.Sprintf("%x", sha256.Sum256(journal.State)) != journal.SHA256 {
		t.Fatal("invalid Hosting journal", err)
	}
	var state struct{ Reserved *uint64 }
	if err := json.Unmarshal(journal.State, &state); err != nil || state.Reserved == nil {
		t.Fatal("invalid Hosting reserve", err)
	}
	return *state.Reserved
}

func transferInstalledBody(t *testing.T, streams [2]net.Conn) {
	t.Helper()
	payload := make([]byte, 33<<20)
	_, _ = rand.New(rand.NewSource(1109)).Read(payload)
	written := make(chan error, 1)
	began := time.Now()
	go func() {
		n, err := streams[0].Write(payload)
		if err == nil && n != len(payload) {
			err = io.ErrShortWrite
		}
		written <- err
	}()
	digest := sha256.New()
	n, err := io.CopyN(digest, streams[1], int64(len(payload)))
	if err != nil {
		_ = streams[0].Close()
	}
	writeErr := <-written
	got := fmt.Sprintf("%x", digest.Sum(nil))
	t.Logf("body %d bytes, SHA-256 %s, elapsed %s", n, got, time.Since(began))
	if err != nil || writeErr != nil || n != int64(len(payload)) || got != "0a586d89f6fec850a3fd48b7aeb1a229161964327094944882adba385d9f6ac9" {
		t.Fatal("installed body mismatch", err, writeErr)
	}
}

type installedJoinHolder interface {
	net.Conn
	WaitInstalledRefill(context.Context) (bool, error)
	WaitInstalledPeerClose(context.Context) error
	CloseAfterTerminal() error
	CleanupResult() (error, bool)
}

func closeInstalledJoin(t *testing.T, ctx context.Context, streams [2]net.Conn) {
	t.Helper()
	var holders [2]installedJoinHolder
	wait, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	for side, stream := range streams {
		holder, ok := stream.(installedJoinHolder)
		if !ok {
			t.Fatalf("missing installed JOIN holder operations on %T", stream)
		}
		holders[side] = holder
		observed, err := holder.WaitInstalledRefill(wait)
		t.Logf("holder %d refill observed=%t result=%v", side, observed, err)
		if err != nil {
			t.Fatal("waiting for original JOIN refill", err)
		}
	}
	initiating := make(chan error, 1)
	go func() { initiating <- holders[0].CloseAfterTerminal() }()
	peer, cancelPeer := context.WithTimeout(ctx, 3*time.Second)
	defer cancelPeer()
	proof := holders[1].WaitInstalledPeerClose(peer)
	t.Logf("decoded original peer CLOSE=%t", proof == nil)
	if proof != nil {
		t.Error("original peer CLOSE", proof)
	}
	responding := holders[1].Close()
	for side, work := range []error{<-initiating, responding} {
		cleanup, joined := holders[side].CleanupResult()
		t.Logf("holder %d work=%v cleanup=%v joined=%t", side, work, cleanup, joined)
		if work != nil || cleanup != nil || !joined {
			t.Errorf("holder %d retirement failed", side)
		}
	}
}
