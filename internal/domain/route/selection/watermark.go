package selection

import (
	generationstore "github.com/dianabuilds/ardents-network/internal/storage/generation"
)

type generationWatermark struct {
	generation uint64
	name       string
}

func loadWatermark(root string) (generationWatermark, bool, error) {
	generation, name, exists, err := generationstore.LoadWatermark(root, readBounded, "entry generation watermark is invalid")
	if err != nil || !exists {
		return generationWatermark{}, exists, err
	}
	return generationWatermark{generation: generation, name: name}, true, nil
}
