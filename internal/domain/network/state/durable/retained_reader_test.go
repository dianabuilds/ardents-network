package durable

import (
	"bytes"
	"os"
	"testing"
)

// The repair reader mutates nothing, so it refuses what it cannot remove. Its
// refusal is a recorded repair admission; the writable retained opening owns
// the removal, after which the reader needs no full Open.
func TestRetainedReaderRefusesStagingUntilRetainedOpeningRemovesIt(t *testing.T) {
	for _, leftover := range interruptedStagingLeftovers {
		t.Run(leftover.name, func(t *testing.T) {
			path, controlName, control, generation := retainedTestHistory(t)
			left, err := leftover.plant(path)
			if err != nil {
				t.Fatal(err)
			}
			before := retainedTreeOf(t, path)
			if reader, err := OpenRetainedReader(path, testLimits()); err == nil {
				_ = reader.Close()
				t.Fatal("repair reader admitted the staging of an interrupted transaction")
			}
			retainedTreeUnchanged(t, path, before)
			retained, err := OpenRetained(path, testLimits())
			if err != nil {
				t.Fatalf("retained open refused its interrupted staging: %v", err)
			}
			if err := retained.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(left); !os.IsNotExist(err) {
				t.Fatalf("retained open left its interrupted staging: %v", err)
			}
			reader, err := OpenRetainedReader(path, testLimits())
			if err != nil {
				t.Fatalf("repair reader still refused after the retained opening: %v", err)
			}
			defer reader.Close()
			if current, generations, err := reader.ReadState(); err != nil || current != generation.Name || len(generations) != 1 {
				t.Fatalf("repair reader State: current=%q count=%d err=%v", current, len(generations), err)
			}
			if name, raw, err := reader.ReadControl(); err != nil || name != controlName || !bytes.Equal(raw, control) {
				t.Fatalf("repair reader control: name=%q raw=%q err=%v", name, raw, err)
			}
		})
	}
}
