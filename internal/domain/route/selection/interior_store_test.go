package selection

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route"
)

func TestInteriorReopenRetainsPairDeadlineAndFloor(t *testing.T) {
	now := time.Unix(1900000000, 0).UTC()
	member := func(id byte) route.Member {
		return route.Member{NodeID: [32]byte{id}, PublicKey: [32]byte{id + 10}, FamilyID: [32]byte{id + 20}, RecordDigest: [32]byte{id + 30}, DutyGeneration: 1, Domain: 1, NotAfter: now.Add(time.Hour)}
	}
	entries := [2]route.Member{member(1), member(2)}
	entryEnd := now.Add(time.Hour)
	candidates := []route.Member{member(3), member(4), member(5)}
	root := filepath.Join(t.TempDir(), "interior")
	owner, err := openInteriorStoreMode(t.Context(), root, [32]byte{1}, 1, closedSetEither)
	if err != nil {
		t.Fatal(err)
	}
	first, err := owner.selectPair(t.Context(), candidates, entries, now, entryEnd)
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.close(); err != nil {
		t.Fatal(err)
	}
	owner, err = openInteriorStoreMode(t.Context(), root, [32]byte{1}, 1, closedSetEither)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.close()
	second, err := owner.selectPair(t.Context(), candidates, entries, now.Add(time.Minute), entryEnd)
	if err != nil || second != first {
		t.Fatal("reopen renewed or replaced pair", err)
	}
	if _, err := owner.selectPair(t.Context(), candidates, entries, now.Add(-time.Second), entryEnd); err == nil {
		t.Fatal("reopen reset time floor")
	}
	if _, err := owner.selectPair(t.Context(), []route.Member{first.Members[1]}, entries, now.Add(time.Minute), entryEnd); err == nil {
		t.Fatal("unavailable member caused redraw")
	}
	before, err := os.ReadFile(filepath.Join(root, "watermark"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.selectPair(t.Context(), candidates, [2]route.Member{member(6), member(7)}, now.Add(time.Minute), entryEnd); err == nil {
		t.Fatal("different Entry pair accepted within the Interior horizon")
	}
	after, err := os.ReadFile(filepath.Join(root, "watermark"))
	if err != nil || string(after) != string(before) {
		t.Fatal("refusal changed durable generation", err)
	}
}
