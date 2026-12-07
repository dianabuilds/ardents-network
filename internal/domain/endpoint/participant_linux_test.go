//go:build linux

package endpoint

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/execution"
)

func TestCanceledParticipantDoesNotReadStartupOrReportProgress(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	phase, err := Run(ctx, root, func(context.Context, Progress) error { t.Fatal("canceled participant emitted progress"); return nil })
	if phase != "installed-startup" || !errors.Is(err, context.Canceled) || !errors.Is(err, ErrUnavailable) {
		t.Fatal(phase, err)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("startup root changed", err)
	}
}

func TestInstalledExecutionCleanupPreservesFailureDuringRequestedShutdown(t *testing.T) {
	for _, cleanup := range []error{context.Canceled, fmt.Errorf("original worker join: %w", context.Canceled)} {
		if failure := withExecutionCleanup(context.Canceled, cleanup); !errors.Is(failure, ErrUnavailable) ||
			!errors.Is(failure, cleanup) || !errors.Is(failure, context.Canceled) {
			t.Fatalf("shutdown lost its independent Execution cleanup cause: %v", failure)
		}
	}
	if got := withExecutionCleanup(context.Canceled, nil); got != context.Canceled {
		t.Fatalf("clean Execution shutdown changed the request cancellation: %v", got)
	}
	if got := withExecutionCleanup(nil, nil); got != nil {
		t.Fatalf("clean Execution join returned %v", got)
	}
}

func TestSnapshotFailureReportObservesBothOwners(t *testing.T) {
	for _, owner := range []string{"participant", "caller"} {
		t.Run(owner, func(t *testing.T) {
			participant, cancelParticipant := context.WithCancel(t.Context())
			caller, cancelCaller := context.WithCancel(t.Context())
			defer cancelParticipant()
			defer cancelCaller()
			entered := make(chan struct{})
			done := make(chan error, 1)
			go func() {
				done <- reportSnapshotFailure(participant, caller, func(ctx context.Context, _ Progress) error {
					close(entered)
					<-ctx.Done()
					return ctx.Err()
				}, Progress{})
			}()
			<-entered
			if owner == "participant" {
				cancelParticipant()
			} else {
				cancelCaller()
			}
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("report error = %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("report did not observe owner cancellation")
			}
			if owner == "participant" && caller.Err() != nil || owner == "caller" && participant.Err() != nil {
				t.Fatal("test canceled both original owners")
			}
		})
	}
}

func TestSnapshotFailureReportRefusesCanceledCallerBeforeOutput(t *testing.T) {
	caller, cancel := context.WithCancel(t.Context())
	cancel()
	err := reportSnapshotFailure(t.Context(), caller, func(context.Context, Progress) error {
		t.Fatal("canceled caller reached report")
		return nil
	}, Progress{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled caller = %v", err)
	}
}

func TestReaderDeclarationDoesNotAcquirePublisherGrant(t *testing.T) {
	encode := func(n byte) string { key := [32]byte{n}; return hex.EncodeToString(key[:]) }
	plan := HeadlessPlan{Role: "reader", BrokerID: encode(1), ConnectionPrincipal: encode(2), AdministrationPrincipal: "not-an-identity"}
	config, err := installedLocalConfig(plan)
	if err != nil || len(config.Grants) != 1 || config.Grants[0].Surface != execution.Connection {
		t.Fatal(config, err)
	}
	plan.Role = ""
	if _, err := installedLocalConfig(plan); err == nil {
		t.Fatal("dual-role declaration ignored invalid Publisher identity")
	}
}

func TestSourceInputRefusesOriginalPreparationLossBeforeRead(t *testing.T) {
	root := t.TempDir()
	encoded := func(n byte) string { key := [32]byte{n}; return hex.EncodeToString(key[:]) }
	plan := HeadlessPlan{NetworkStateRoot: filepath.Join(root, "state"), TimeConfidenceFile: filepath.Join(root, "clock"), NetworkID: encoded(1), ClosedProfileAuthority: encoded(2), NetworkAuthorities: []string{encoded(3)}, NetworkThreshold: 1}
	source := SourcePlan{ClockObservedAt: time.Now().UTC().Format(time.RFC3339), OrderSeed: encoded(4), ClientCertificate: filepath.Join(root, "missing-certificate")}
	source.Sources = make([]struct {
		Address        string `json:"address"`
		ServerName     string `json:"server_name"`
		Identity       string `json:"identity"`
		Family         string `json:"family"`
		EndpointHandle string `json:"endpoint_handle"`
		RootCA         string `json:"root_ca"`
		LeafKeyDigest  string `json:"leaf_key_digest"`
	}, 2)
	lost := errors.New("original preparation lost")
	_, err := NetworkConfig(plan, source, func() error { return lost })
	if !errors.Is(err, lost) || errors.Is(err, os.ErrNotExist) {
		t.Fatal("read preceded original check", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatal("configuration touched runtime roots", err)
	}
}

type participantTestReader struct {
	failure chan error
	close   func() error
}

func (reader participantTestReader) Failed() <-chan error { return reader.failure }
func (reader participantTestReader) Close() error         { return reader.close() }

func TestRunningParticipantStopsAndJoinsOnOwnerFailure(t *testing.T) {
	for _, source := range []string{"execution", "reader", "administration", "network", "cancel", "failure-during-stop"} {
		t.Run(source, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				failure := errors.New(source)
				execution := make(chan error, 1)
				reader := participantTestReader{failure: make(chan error, 1)}
				// A Reader-only participant has no Administration listener.
				var administration chan error
				if source == "administration" {
					administration = make(chan error, 1)
				}
				networkFailure := make(chan error, 1)
				networkJoined := false
				waitNetwork := func(ctx context.Context) error {
					defer func() { networkJoined = true }()
					select {
					case <-ctx.Done():
						return nil
					case err := <-networkFailure:
						return err
					}
				}
				readerClosing := false
				allowJoin := make(chan struct{})
				reader.close = func() error {
					if ctx.Err() == nil || !networkJoined {
						t.Error("joined Reader before revoking admission and joining Network waiter")
					}
					readerClosing = true
					<-allowJoin
					if source == "failure-during-stop" {
						return failure
					}
					return nil
				}
				result := make(chan error, 1)
				go func() { result <- runParticipant(ctx, cancel, waitNetwork, execution, reader, administration) }()
				synctest.Wait()
				if readerClosing || ctx.Err() != nil {
					t.Fatal("healthy participant stopped")
				}
				switch source {
				case "execution":
					execution <- failure
				case "reader":
					reader.failure <- failure
				case "administration":
					administration <- failure
				case "network":
					networkFailure <- failure
				default:
					cancel()
				}
				synctest.Wait()
				if !readerClosing || len(result) != 0 {
					t.Fatalf("participant omitted physical join: closing=%t returned=%t", readerClosing, len(result) != 0)
				}
				close(allowJoin)
				err := <-result
				if source == "cancel" {
					if err != nil {
						t.Fatalf("requested stop = %v", err)
					}
				} else if !errors.Is(err, failure) {
					t.Fatalf("participant lost %s cause: %v", source, err)
				}
			})
		})
	}
}
