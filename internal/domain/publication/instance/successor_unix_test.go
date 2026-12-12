//go:build linux || darwin

package instance

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/publication"
	"github.com/dianabuilds/ardents-network/internal/domain/publication/durable"
)

func TestNativeSuccessor(t *testing.T) {
	for _, mode := range []string{"retry", "foreign", "wrong-authority", "rollback", "equal", "malformed", "lost", "lost-after-accept", "uncertain", "competing", "held"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				cfg := nativeConfig(t)
				cfg.NotAfter = cfg.NotBefore.Add(4 * time.Second)
				root, err := Initialize(ctx, cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer root.Close()
				old := root.state.request
				response := fixtureResponse(old, 7, 3)
				if _, err = root.Accept(ctx, response); err != nil {
					t.Fatal(err)
				}
				cred, err := root.Credential(ctx)
				if err != nil {
					t.Fatal(err)
				}
				h := durable.Config{Root: filepath.Join(filepath.Dir(cfg.Root), "history"), Target: cred.Delegation().Target, Network: cfg.NetworkID}
				history, err := durable.Open(ctx, h)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { root.Close(); history.Close() }()
				binding, err := root.Bind(ctx, history)
				if err != nil {
					t.Fatal(err)
				}
				if err = binding.Consume(ctx); err != nil {
					t.Fatal(err)
				}
				cfg.NotBefore = cfg.NotAfter
				cfg.NotAfter = cfg.NotBefore.Add(time.Hour)
				prepare := func() ([]byte, error) { return SuccessorRequest(ctx, cfg, h.Root, h.Target) }
				if mode == "held" {
					time.Sleep(time.Until(cfg.NotBefore))
					if _, err = prepare(); err == nil {
						t.Fatal("live Instance released")
					}
				}
				if err = root.Close(); err != nil {
					t.Fatal(err)
				}
				if mode == "held" {
					if _, err = prepare(); err == nil {
						t.Fatal("leased history released")
					}
				}
				if err = history.Close(); err != nil {
					t.Fatal(err)
				}
				if mode == "retry" {
					if _, err = prepare(); err == nil {
						t.Fatal("future interval bypassed actual expiry")
					}
					if _, err = Initialize(ctx, cfg); err == nil {
						t.Fatal("implicit successor")
					}
					if raw, err := ReadRequest(ctx, cfg.Root); err != nil || !bytes.Equal(raw, publication.EncodeServiceRequest(old)) {
						t.Fatal("old request changed", err)
					}
				}
				if mode == "retry" {
					time.Sleep(time.Until(cfg.NotBefore) - time.Nanosecond)
					if _, err = prepare(); err == nil {
						t.Fatal("early by one nanosecond")
					}
				}
				time.Sleep(time.Until(cfg.NotBefore))
				if !time.Now().Equal(cfg.NotBefore) {
					t.Fatal("missed exact boundary")
				}
				floor := filepath.Join(h.Root, "floor")
				if mode == "uncertain" {
					reopened, err := Open(ctx, cfg.Root)
					if err != nil {
						t.Fatal(err)
					}
					fault := errors.New("post-rename")
					reopened.flush = func(string) error { return fault }
					if _, err = reopened.prepareSuccessor(ctx, cfg, h.Root, h.Target); !errors.Is(err, fault) {
						t.Fatal(err)
					}
					if !errors.Is(reopened.Close(), fault) {
						t.Fatal("ambiguous owner acknowledged")
					}
				}
				if mode == "retry" {
					canceled, cancel := context.WithCancel(ctx)
					cancel()
					if _, err = SuccessorRequest(canceled, cfg, h.Root, h.Target); !errors.Is(err, context.Canceled) {
						t.Fatal(err)
					}
					wrong := h.Target
					wrong[0] ^= 1
					if _, err = SuccessorRequest(ctx, cfg, h.Root, wrong); err == nil {
						t.Fatal("target")
					}
					wrongConfig := cfg
					wrongConfig.NetworkID[0] ^= 1
					if _, err = SuccessorRequest(ctx, wrongConfig, h.Root, h.Target); err == nil {
						t.Fatal("network")
					}
					overlap := cfg
					overlap.NotBefore = cfg.NotBefore.Add(-time.Second)
					if _, err = SuccessorRequest(ctx, overlap, h.Root, h.Target); err == nil {
						t.Fatal("one-second overlap")
					}
					other := h
					other.Root = h.Root + "-other"
					if _, err = durable.PrepareRoot(ctx, other); err != nil {
						t.Fatal(err)
					}
					if err = os.WriteFile(filepath.Join(other.Root, "floor"), []byte("7\n"), 0600); err != nil {
						t.Fatal(err)
					}
					if _, err = SuccessorRequest(ctx, cfg, other.Root, h.Target); err == nil {
						t.Fatal("substituted history")
					}
				}
				var concurrent [6][]byte
				if mode == "competing" {
					var wg sync.WaitGroup
					for i := range concurrent {
						wg.Go(func() { concurrent[i], _ = prepare() })
					}
					wg.Wait()
				}
				raw, err := prepare()
				if err != nil {
					t.Fatal(err)
				}
				for _, got := range concurrent {
					if got != nil && !bytes.Equal(got, raw) {
						t.Fatal("two keys")
					}
				}
				next, err := publication.ParseServiceRequest(raw)
				if err != nil || next.InstancePublic == old.InstancePublic || next.NotBefore != old.NotAfter {
					t.Fatal("successor", err)
				}
				if again, err := prepare(); err != nil || !bytes.Equal(raw, again) {
					t.Fatal("retry", err)
				}
				if again, err := ReadRequest(ctx, cfg.Root); err != nil || !bytes.Equal(raw, again) {
					t.Fatal("reopen", err)
				}
				signed := fixtureResponse(next, 8, 3)
				if _, err = AcceptResponse(ctx, cfg.Root, signed); err == nil {
					t.Fatal("history bypass")
				}
				accept := func() (Acceptance, error) { return AcceptSuccessor(ctx, cfg.Root, signed, h.Root) }
				switch mode {
				case "lost":
					if err = os.Remove(floor); err != nil {
						t.Fatal(err)
					}
					if _, err = prepare(); err == nil {
						t.Fatal("missing history")
					}
					if _, err = accept(); err == nil {
						t.Fatal("accepted without history")
					}
					return
				case "foreign", "wrong-authority", "rollback", "equal", "malformed":
					switch mode {
					case "foreign":
						signed = response
					case "wrong-authority":
						signed = fixtureAuthorityResponse(next, 8, 3, 0x21)
					case "rollback":
						signed = fixtureResponse(next, 6, 3)
					case "equal":
						signed = fixtureResponse(next, 7, 3)
					case "malformed":
						signed[len(signed)-1] ^= 1
					}
					if _, err = accept(); err == nil {
						t.Fatal("invalid response")
					}
					reopened, err := Open(ctx, cfg.Root)
					if err != nil {
						t.Fatal(err)
					}
					defer reopened.Close()
					if len(reopened.state.private) != 0 || reopened.state.phase != Conflicting && reopened.state.phase != Rejected {
						t.Fatal("nonterminal rejection")
					}
					return
				}
				accepted, err := accept()
				if err != nil || accepted.Generation != 8 {
					t.Fatal("accept", err)
				}
				if again, err := accept(); err != nil || again != accepted {
					t.Fatal("accept retry", err)
				}
				if data, err := os.ReadFile(floor); err != nil || string(data) != "7\n" {
					t.Fatal("premature advance", err)
				}
				if mode == "lost-after-accept" {
					if err = os.Remove(floor); err != nil {
						t.Fatal(err)
					}
				}
				owner, err := Open(ctx, cfg.Root)
				if err != nil {
					t.Fatal(err)
				}
				defer owner.Close()
				persisted, err := durable.Open(ctx, h)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { owner.Close(); persisted.Close() }()
				bound, err := owner.Bind(ctx, persisted)
				if mode == "lost-after-accept" {
					if err == nil {
						t.Fatal("lost floor bypass")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				defer bound.Close()
				if err = bound.Consume(ctx); err != nil {
					t.Fatal(err)
				}
				if got, err := persisted.Floor(ctx); err != nil || got != 8 {
					t.Fatal(got, err)
				}
			})
		})
	}
}
