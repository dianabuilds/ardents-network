//go:build linux

package worker

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"syscall"
	"testing"
)

func TestAttachmentHandoffChecksPendingPeer(t *testing.T) {
	for _, test := range []struct {
		name string
		send func(*net.UnixConn) error
		want error
	}{
		{"quiet", func(*net.UnixConn) error { return nil }, nil},
		{"closed", (*net.UnixConn).Close, io.EOF},
		{"early-byte", func(peer *net.UnixConn) error { _, err := peer.Write([]byte{1}); return err }, errEarlyWorkerByte},
	} {
		t.Run(test.name, func(t *testing.T) {
			attachment, peer := attachmentPair(t)
			if err := test.send(peer); err != nil {
				t.Fatal(err)
			}
			// The interrupt deadline won. Observe exactly what is pending at
			// the final transfer boundary, before a bridge could send OPEN.
			if err := attachment.checkHandoff(); !errors.Is(err, test.want) {
				t.Fatalf("pending peer: got %v, want %v", err, test.want)
			}
		})
	}
}

func TestAttachmentHandoffRetainsControlRefusal(t *testing.T) {
	senderless := syscall.UnixCredentials(&syscall.Ucred{})
	if checkControl(senderless, 0, uint32(os.Getpid()), uint32(os.Getuid()), true) == nil {
		t.Fatal("EOF credential authenticated a byte")
	}
	for _, rights := range []bool{false, true} {
		attachment, peer := attachmentPair(t)
		var control []byte
		if rights {
			control = syscall.UnixRights(int(os.Stderr.Fd()))
		} else {
			attachment.pid++
		}
		if _, _, err := peer.WriteMsgUnix([]byte{1}, control, nil); err != nil {
			t.Fatal(err)
		}
		if err := attachment.checkHandoff(); err == nil || err.Error() != "document worker attachment credentials or descriptors are invalid" {
			t.Fatalf("pending control refusal (SCM_RIGHTS=%t): %v", rights, err)
		}
	}
}

func TestAttachmentHandoffLeavesSoleReaderUsable(t *testing.T) {
	attachment, peer := attachmentPair(t)
	handoff, interrupt := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- attachment.AwaitHandoff(handoff) }()
	interrupt()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Write([]byte{0xff}); err != nil {
		t.Fatal(err)
	}
	var next [1]byte
	if _, err := io.ReadFull(attachment, next[:]); err != nil || next[0] != 0xff {
		t.Fatalf("first protocol byte after handoff: %x, %v", next, err)
	}
}
