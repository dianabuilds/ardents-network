package launch

import (
	"slices"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/generation"
)

func TestGenerationWriteOrderKeepsCanonicalInventory(t *testing.T) {
	canonical := generation.Names()
	files := make(map[string][]byte)
	for _, name := range canonical {
		files[name] = []byte("same")
	}
	files[canonical[0]] = []byte("largest")
	files[canonical[6]] = []byte("x")
	want := []string{canonical[6]}
	want = append(want, canonical[1:6]...)
	want = append(want, canonical[7:]...)
	want = append(want, canonical[0])
	if got := generationWriteOrder(files); !slices.Equal(got, want) {
		t.Fatalf("write order %v, want %v", got, want)
	}
	if !slices.Equal(canonical, generation.Names()) {
		t.Fatal("changed canonical inventory")
	}
}
