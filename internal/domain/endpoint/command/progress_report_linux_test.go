//go:build linux

package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint"
)

func TestPublicationFailureStageOmitsPermissionFields(t *testing.T) {
	var out bytes.Buffer
	err := reportInstalledProgress(context.Background(), &out, endpoint.Progress{Phase: "publication-instance-successor-required", Role: "private-role", Digest: [32]byte{1}})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]string
	if err := json.Unmarshal(out.Bytes(), &fields); err != nil || len(fields) != 3 || fields["outcome"] != "unavailable" || fields["phase"] != "publication-instance-successor-required" {
		t.Fatal("publication refusal lost or added unrelated fields", fields, err)
	}
	if record, present, err := runtimeevent.Decode(out.Bytes()); err != nil || !present || record.Kind != "endpoint.start-installed" || record.Phase != fields["phase"] {
		t.Fatal("publication refusal did not survive the local diagnostic projection", record, err)
	}
}

func TestBlockedPermissionProgressReturnsOnCancellation(t *testing.T) {
	for _, phase := range []string{"permission-pending", "permission-accepted", "publication-instance-successor-required"} {
		t.Run(phase, func(t *testing.T) {
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = reader.Close(); _ = writer.Close() })
			fd := int(writer.Fd())
			if err := syscall.SetNonblock(fd, true); err != nil {
				t.Fatal(err)
			}
			for {
				_, err := syscall.Write(fd, make([]byte, 4096))
				if errors.Is(err, syscall.EAGAIN) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			entered, done := make(chan struct{}), make(chan error, 1)
			go func() {
				close(entered)
				done <- reportInstalledProgress(ctx, writer, endpoint.Progress{Phase: phase, Role: "reader"})
			}()
			<-entered
			select {
			case err := <-done:
				t.Fatalf("full pipe returned before cancellation: %v", err)
			case <-time.After(20 * time.Millisecond):
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("blocked progress = %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("blocked progress ignored cancellation")
			}
		})
	}
}

func TestProgressUsesParticipantCancellation(t *testing.T) {
	parent := t.Context()
	participant, cancel := context.WithCancel(parent)
	var out bytes.Buffer
	report := installedProgressReporter(&out)
	cancel()
	if err := report(participant, endpoint.Progress{Phase: "permission-pending", Role: "reader"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("participant cancellation = %v", err)
	}
	if parent.Err() != nil || out.Len() != 0 {
		t.Fatalf("parent canceled or report escaped: parent=%v output=%q", parent.Err(), out.String())
	}
}

func TestPermissionProgressRefusesUninterruptibleRegularFile(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "endpoint-progress")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := reportInstalledProgress(t.Context(), file, endpoint.Progress{Phase: "permission-pending", Role: "reader", Digest: [32]byte{1}}); err == nil {
		t.Fatal("uninterruptible regular progress output was accepted")
	}
}

func TestPermissionProgressHasSafeIdentityWithoutLosingLocalExchange(t *testing.T) {
	for _, phase := range []string{"permission-pending", "permission-accepted"} {
		var out bytes.Buffer
		if err := reportInstalledProgress(context.Background(), &out, endpoint.Progress{Phase: phase, Role: "private-role", Digest: [32]byte{1}}); err != nil {
			t.Fatal(err)
		}
		var local map[string]string
		if err := json.Unmarshal(out.Bytes(), &local); err != nil || local["request_digest"] == "" || local["role"] != "private-role" {
			t.Fatal("permission workflow changed", err)
		}
		record, present, err := runtimeevent.Decode(out.Bytes())
		if err != nil || !present || record.Kind != "endpoint.start-installed" || record.Phase != phase {
			t.Fatal("progress not recognized", record, err)
		}
		safe, _ := json.Marshal(record)
		if strings.Contains(string(safe), "private-role") || strings.Contains(string(safe), local["request_digest"]) {
			t.Fatal("permission identity escaped projection")
		}
	}
	var out bytes.Buffer
	if err := reportInstalledProgress(context.Background(), &out, endpoint.Progress{Phase: "PRIVATE-unknown", Role: "private-role"}); err == nil || out.Len() != 0 {
		t.Fatal("unknown progress exported")
	}
}
