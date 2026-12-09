//go:build linux || darwin

package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"

	noderuntime "github.com/dianabuilds/ardents-network/internal/domain/node/runtime"
	"github.com/dianabuilds/ardents-network/internal/host/commandoutput"
)

func TestMain(m *testing.M) {
	if code, handled := commandoutput.RunHelper(os.Args[1:]); handled {
		syscall.Exit(code)
	}
	os.Exit(m.Run())
}

type blockedOutputRole struct {
	serving         context.Context
	stopped, joined chan struct{}
	closeResult     error
}

func (r *blockedOutputRole) Stop()                                    { close(r.stopped) }
func (r *blockedOutputRole) Retirement() (context.Context, time.Time) { return r.serving, time.Time{} }
func (r *blockedOutputRole) Close() error {
	<-r.joined
	r.closeResult = errors.New("late role close")
	return r.closeResult
}
func (r *blockedOutputRole) JoinedOutcome() string {
	if r.closeResult != nil {
		return "failed"
	}
	return "canceled"
}
func (r *blockedOutputRole) JoinedFailureOwners() (string, string) {
	if r.closeResult != nil {
		return "node", "hosting"
	}
	return "", ""
}

func fullOutputPipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close(); _ = writer.Close() })
	fd := int(writer.Fd())
	if err := syscall.SetNonblock(fd, true); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 4096)
	for {
		_, err := syscall.Write(fd, data)
		if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return reader, writer
}

func TestBlockedNodeOutputDoesNotDelayStopOrJoinedFailure(t *testing.T) {
	_, out := fullOutputPipe(t)
	_, diagnostic := fullOutputPipe(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	role := &blockedOutputRole{serving: ctx, stopped: make(chan struct{}), joined: make(chan struct{})}
	entered, notice, released := make(chan struct{}), make(chan struct{}), make(chan struct{})
	late := errors.New("late State close")
	result := make(chan noderuntime.InvocationCompletion, 1)
	go func() {
		result <- noderuntime.SuperviseInvocation(ctx, role, 10*time.Millisecond, func(announcement context.Context) error {
			close(entered)
			return writeEventContext(announcement, out, "node.join", "listening", "original-duty", "", "", "")
		}, func(noticeCtx context.Context) {
			close(notice)
			_ = writeEventContext(noticeCtx, diagnostic, "node.join", "retiring", "completion-unavailable", "", "", "")
		}, func() error { close(released); return late })
	}()
	<-entered
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case <-role.stopped:
	case <-time.After(time.Second):
		t.Fatal("blocked stdout held Node stop")
	}
	select {
	case <-released:
		t.Fatal("State released before actual role join")
	default:
	}
	select {
	case <-notice:
	case <-time.After(time.Second):
		t.Fatal("original stop deadline was not observed")
	}
	close(role.joined)
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("blocked stderr delayed State release after physical join")
	}
	select {
	case got := <-result:
		if !got.TimedOut || got.Outcome != "failed" || got.CleanupOwner != "hosting" || !errors.Is(got.AuthorityReleaseError, late) || got.AnnouncementError != nil {
			t.Fatalf("joined result lost timeout or late failure: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked stderr held joined completion")
	}
	select {
	case <-released:
	default:
		t.Fatal("State was not released after join")
	}
}

func TestBlockedNodeOutputDoesNotHoldAlreadyRetiredRole(t *testing.T) {
	_, out := fullOutputPipe(t)
	ctx, retire := context.WithCancel(t.Context())
	defer retire()
	role := &blockedOutputRole{serving: ctx, stopped: make(chan struct{}), joined: make(chan struct{})}
	entered, released := make(chan struct{}), make(chan struct{})
	result := make(chan noderuntime.InvocationCompletion, 1)
	go func() {
		result <- noderuntime.SuperviseInvocation(t.Context(), role, time.Second, func(ctx context.Context) error {
			close(entered)
			return writeEventContext(ctx, out, "node.join", "listening", "original-duty", "", "", "")
		}, func(context.Context) { t.Error("joined role reached timeout") }, func() error { close(released); return nil })
	}()
	<-entered
	time.Sleep(20 * time.Millisecond)
	retire()
	close(role.joined)
	select {
	case <-released:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("blocked stdout held a retired role and its State")
	}
	select {
	case got := <-result:
		if got.AnnouncementError != nil || got.Outcome != "failed" || got.CleanupOwner != "hosting" {
			t.Fatalf("retired role result changed: %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("retired role was not joined")
	}
}

func TestNodeReportRefusesUninterruptibleRegularFile(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "node-report")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := writeEventContext(t.Context(), file, "node.join", "listening", "original-duty", "", "", ""); err == nil {
		t.Fatal("uninterruptible regular output was accepted")
	}
}

func TestNodeReportWritesOrdinaryPipe(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	if err := writeEventContext(t.Context(), writer, "node.join", "listening", "original-duty", "", "", ""); err != nil {
		t.Fatal(err)
	}
	var event map[string]string
	if err := json.NewDecoder(reader).Decode(&event); err != nil || event["phase"] != "listening" || event["outcome"] != "original-duty" {
		t.Fatalf("ordinary output = %v, %v", event, err)
	}
}

func TestNodeTerminalReportOnBrokenPipe(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	role := &blockedOutputRole{serving: ctx, stopped: make(chan struct{}), joined: make(chan struct{})}
	close(role.joined)
	stateErr := errors.New("State close failed")
	result := noderuntime.SuperviseInvocation(ctx, role, time.Second,
		func(context.Context) error { cancel(); return nil },
		func(context.Context) { t.Error("unexpected timeout on joined role") },
		func() error { return stateErr },
	)
	if result.Outcome != "failed" || result.FirstOwner != "node" || result.CleanupOwner != "hosting" || !errors.Is(result.AuthorityReleaseError, stateErr) {
		t.Fatalf("unexpected retained result: %+v", result)
	}
	fact := noderuntime.FailureDiagnostic{Kind: "logical", Phase: "serving", Cause: "owner-refusal", ElapsedMS: 17}
	firstFailure := func() *noderuntime.FailureDiagnostic { return &fact }
	for _, operation := range []string{forwardingOperation, "node.issuer", "node.descriptor", "node.introduction", "node.join"} {
		t.Run(operation, func(t *testing.T) {
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Close()
			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}
			if err := writeEventContext(t.Context(), writer, operation, "joined", "failed", "node", "hosting", failureDiagnostic(firstFailure())); !errors.Is(err, syscall.EPIPE) {
				t.Fatalf("native report write = %v, want EPIPE", err)
			} else {
				t.Logf("native report write = %v (EPIPE)", err)
			}
			checkReport := func(report func(io.Writer) int, wantCode int, wantEvent map[string]string) {
				t.Helper()
				if code := report(writer); code != 2 {
					t.Errorf("%s/%s on EPIPE = %d, want 2", wantEvent["phase"], wantEvent["outcome"], code)
				}
				var out bytes.Buffer
				code := report(&out)
				var event map[string]string
				if err := json.Unmarshal(out.Bytes(), &event); err != nil || code != wantCode || !maps.Equal(event, wantEvent) {
					t.Fatalf("working report = %q, exit %d, decode error %v; want %v, exit %d", out.String(), code, err, wantEvent, wantCode)
				}
			}
			checkReport(func(out io.Writer) int {
				return reportCompletion(out, operation, result, firstFailure)
			}, 1, map[string]string{
				"operation": operation, "phase": "joined", "outcome": "failed", "first_owner": "node", "cleanup_owner": "hosting",
				"first_failure": `{"kind":"logical","phase":"serving","cause":"owner-refusal","elapsed_ms":17}`,
			})
			checkReport(func(out io.Writer) int {
				return reportCompletion(out, operation, noderuntime.InvocationCompletion{Outcome: "canceled"}, firstFailure)
			}, 130, map[string]string{"operation": operation, "phase": "joined", "outcome": "canceled"})
			checkReport(func(out io.Writer) int {
				return startupRefusal(out, operation, errors.New("startup failed"), stateErr)
			}, 1, map[string]string{"operation": operation, "phase": "refused", "outcome": "startup-unavailable", "cleanup_owner": "network"})
		})
	}
}

type signalOutputRole struct {
	serving      context.Context
	joined       chan struct{}
	marker, gate *os.File
	closeResult  error
}

func (r *signalOutputRole) Stop()                                    { _, _ = r.marker.Write([]byte{'S'}) }
func (r *signalOutputRole) Retirement() (context.Context, time.Time) { return r.serving, time.Time{} }
func (r *signalOutputRole) Close() error {
	var token [1]byte
	_, _ = io.ReadFull(r.gate, token[:])
	close(r.joined)
	r.closeResult = errors.New("late role close")
	return r.closeResult
}
func (r *signalOutputRole) JoinedOutcome() string {
	if r.closeResult != nil {
		return "failed"
	}
	return "canceled"
}
func (r *signalOutputRole) JoinedFailureOwners() (string, string) {
	if r.closeResult != nil {
		return "node", "hosting"
	}
	return "", ""
}

func TestNodeBlockedOutputReceivesSIGTERM(t *testing.T) {
	if os.Getenv("ARDENTS_TEST_BLOCKED_NODE_SIGNAL") == "1" {
		marker, gate := os.NewFile(3, "marker"), os.NewFile(4, "gate")
		ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM)
		defer cancel()
		role := &signalOutputRole{serving: ctx, joined: make(chan struct{}), marker: marker, gate: gate}
		late := errors.New("late State close")
		result := noderuntime.SuperviseInvocation(ctx, role, 50*time.Millisecond, func(announcement context.Context) error {
			_, _ = marker.Write([]byte{'R'})
			return writeEventContext(announcement, os.Stdout, "node.join", "listening", "original-duty", "", "", "")
		}, func(notice context.Context) {
			_, _ = marker.Write([]byte{'T'})
			_ = writeEventContext(notice, os.Stderr, "node.join", "retiring", "completion-unavailable", "", "", "")
		}, func() error { _, _ = marker.Write([]byte{'A'}); return late })
		if !result.TimedOut || result.Outcome != "failed" || result.CleanupOwner != "hosting" || !errors.Is(result.AuthorityReleaseError, late) || result.AnnouncementError != nil {
			os.Exit(4)
		}
		os.Exit(0)
	}
	_, stdout := fullOutputPipe(t)
	_, stderr := fullOutputPipe(t)
	markerRead, markerWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer markerRead.Close()
	defer markerWrite.Close()
	gateRead, gateWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer gateRead.Close()
	defer gateWrite.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestNodeBlockedOutputReceivesSIGTERM$")
	cmd.Env = append(os.Environ(), "ARDENTS_TEST_BLOCKED_NODE_SIGNAL=1")
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.ExtraFiles = []*os.File{markerWrite, gateRead}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	joined := make(chan error, 1)
	go func() { joined <- cmd.Wait() }()
	waited := false
	t.Cleanup(func() {
		if !waited {
			_ = cmd.Process.Kill()
			<-joined
		}
	})
	readMarker := func(want byte) {
		t.Helper()
		got := make(chan byte, 1)
		go func() {
			var value [1]byte
			if _, err := io.ReadFull(markerRead, value[:]); err == nil {
				got <- value[0]
			}
		}()
		select {
		case value := <-got:
			if value != want {
				t.Fatalf("marker = %q, want %q", value, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("marker %q did not arrive", want)
		}
	}
	readMarker('R')
	time.Sleep(20 * time.Millisecond)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	readMarker('S')
	readMarker('T')
	if _, err := gateWrite.Write([]byte{'J'}); err != nil {
		t.Fatal(err)
	}
	readMarker('A')
	select {
	case err := <-joined:
		waited = true
		if err != nil {
			t.Fatalf("SIGTERM child lost joined result: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("SIGTERM child did not exit after join")
	}
}
