package administration

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"
)

// The Administration socket and handler are real. The owner waits for a
// fixture ACK, then closes its file only when the separate cleanup gate opens.
func TestWithdrawRequestJoinsCleanup(t *testing.T) {
	for _, expire := range []bool{false, true} {
		t.Run(map[bool]string{false: "ack", true: "deadline"}[expire], func(t *testing.T) {
			input, err := os.CreateTemp(t.TempDir(), "withdraw")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = input.Close() })
			ack, release := make(chan struct{}), make(chan struct{})
			acknowledge := sync.OnceFunc(func() { close(ack) })
			releaseCleanup := sync.OnceFunc(func() { close(release) })
			entered := make(chan context.Context, 1)
			cleaning := make(chan error, 1)
			closeResult := make(chan error, 1)
			path, listener := snapshotTestServer(t, testInterface{withdraw: func(ctx context.Context) error {
				entered <- ctx
				select {
				case <-ack:
				case <-ctx.Done():
				}
				cleaning <- ctx.Err()
				<-release
				closeErr := input.Close()
				closeResult <- closeErr
				return errors.Join(ctx.Err(), closeErr)
			}})
			defer acknowledge()
			defer releaseCleanup()
			srv := listener.(*server)
			beforeDial := time.Now()
			peer, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			if err := peer.SetDeadline(beforeDial.Add(25 * time.Second)); err != nil {
				t.Fatal(err)
			}
			// Withhold the request until after the server owns the socket.
			// This bounds acceptance independently of the operation context.
			waitForWithdrawClients(t, srv, 1)
			latestDeadline := time.Now().Add(15 * time.Second)
			if _, err := io.WriteString(peer, "withdraw\n"); err != nil {
				t.Fatal(err)
			}
			if err := peer.CloseWrite(); err != nil {
				t.Fatal(err)
			}
			var ctx context.Context
			select {
			case ctx = <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("Withdraw did not reach its ACK wait")
			}
			wantResponse := "withdrawn\n"
			var wantCause error
			if expire {
				wantResponse = ""
				wantCause = context.DeadlineExceeded
			} else {
				acknowledge()
			}
			select {
			case cause := <-cleaning:
				if cause != wantCause {
					t.Fatal("unexpected end of ACK wait", cause)
				}
			case <-time.After(time.Until(latestDeadline.Add(time.Second))):
				d, bounded := ctx.Deadline()
				t.Fatalf("Withdraw still waiting for ACK after the socket deadline: deadline %v, bounded %t, err %v", d, bounded, ctx.Err())
			}
			if expire {
				d, ok := ctx.Deadline()
				if !ok || d.Before(beforeDial.Add(15*time.Second)) || d.After(latestDeadline) {
					t.Fatal("Withdraw deadline outside socket acceptance bounds", d)
				}
			}
			srv.mu.Lock()
			clients := len(srv.clients)
			srv.mu.Unlock()
			if _, err := input.Stat(); clients != 1 || err != nil {
				t.Fatal("lost original client or file before cleanup", clients, err)
			}
			releaseCleanup()
			response, err := io.ReadAll(peer)
			if err != nil || string(response) != wantResponse {
				t.Fatalf("Withdraw response %q, %v", response, err)
			}
			waitForWithdrawClients(t, srv, 0)
			select {
			case closeErr := <-closeResult:
				if closeErr != nil {
					t.Fatal("original file close failed", closeErr)
				}
			default:
				t.Fatal("client released before original file closed")
			}
		})
	}
}

func waitForWithdrawClients(t *testing.T, srv *server, want int) {
	t.Helper()
	end := time.Now().Add(3 * time.Second)
	for {
		srv.mu.Lock()
		got := len(srv.clients)
		srv.mu.Unlock()
		if got == want {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("Administration has %d clients, want %d", got, want)
		}
		time.Sleep(time.Millisecond)
	}
}
