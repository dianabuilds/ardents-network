package service_test

import (
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/publication/durable"
	"github.com/dianabuilds/ardents-network/internal/domain/publication/instance"
)

// Only the production binding consumes a generation. The ceremony itself
// runs exclusively through the two built commands, including acceptance.
func consumePublication(t *testing.T, instancePath, historyPath string, target, network [32]byte, generation uint64) {
	t.Helper()
	ctx := t.Context()
	history, err := durable.Open(ctx, durable.Config{Root: historyPath, Target: target, Network: network})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := history.Close(); err != nil {
			t.Error(err)
		}
	}()
	root, err := instance.Open(ctx, instancePath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := root.CheckGeneration(ctx, history); err != nil {
		t.Fatal(err)
	}
	binding, err := root.Bind(ctx, history)
	if err != nil {
		t.Fatal(err)
	}
	if err = binding.Consume(ctx); err != nil {
		t.Fatal(err)
	}
	if floor, err := history.Floor(ctx); err != nil || floor != generation {
		t.Fatal("consumption", floor, err)
	}
}
