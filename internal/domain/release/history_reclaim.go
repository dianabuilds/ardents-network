package release

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"

	"github.com/dianabuilds/ardents-network/internal/encoding/hex32"
)

// reclaimGeneration only removes a generation proven older than the durable
// current floors. The original lease remains held throughout confirmation,
// comparison, retirement and the subsequent publication.
func (s *floorStore) reclaimGeneration(expected FloorSet) error {
	if !expected.Complete() {
		return ErrHistoryCapacity
	}
	before, err := s.readBoundedFloorFile(filepath.Join(s.path, "current"), 65)
	if err != nil {
		return err
	}
	if err = s.confirmDurability(); err != nil {
		s.failure = err
		return err
	}
	pointer, err := s.readBoundedFloorFile(filepath.Join(s.path, "current"), 65)
	if err != nil || !bytes.Equal(before, pointer) || len(pointer) != 65 || pointer[64] != '\n' || !hex32.Valid(string(pointer[:64])) {
		return errors.Join(ErrTrustUnavailable, err)
	}
	name := string(pointer[:64])
	current, err := s.readFloorGeneration(s.path, name)
	if err != nil || !floorSetEqual(expected, current) {
		return errors.Join(ErrTrustUnavailable, err)
	}
	genRoot := filepath.Join(s.path, "generations")
	currentArchive, err := s.validateStoredRootArchive(filepath.Join(genRoot, name), current)
	if err != nil {
		return err
	}
	entries, err := s.readFloorStoreDirectory(genRoot, maxFloorGenerationEntries)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		candidate := entry.Name()
		if candidate == name || !entry.IsDir() || !hex32.Valid(candidate) {
			continue
		}
		directory := filepath.Join(genRoot, candidate)
		floors, readErr := s.readFloorGeneration(s.path, candidate)
		if readErr != nil || !supersededFloors(floors, current) {
			continue
		}
		archive, readErr := s.validateStoredRootArchive(directory, floors)
		if readErr != nil || !archiveContained(archive, currentArchive) {
			continue
		}
		// Recovery must be able to inspect this exact tree after a rename or
		// interrupted deletion; readable legacy archives can have names that
		// are not valid writer residue, and must remain untouched.
		if err := s.inspectWriterStage(directory); err != nil {
			continue
		}
		// Reobserve the exact pointer and current archive before any physical
		// retirement. A different pointer is never evidence of supersession.
		again, readErr := s.readBoundedFloorFile(filepath.Join(s.path, "current"), 65)
		check, floorErr := s.readFloorGeneration(s.path, name)
		checkArchive, archiveErr := s.validateStoredRootArchive(filepath.Join(genRoot, name), check)
		if readErr != nil || floorErr != nil || archiveErr != nil || !bytes.Equal(pointer, again) || !floorSetEqual(current, check) || !archivesEqual(currentArchive, checkArchive) {
			return errors.Join(ErrTrustUnavailable, readErr, floorErr, archiveErr)
		}
		if err := s.checkHistoryIdentity(); err != nil {
			return err
		}
		// A renamed candidate has the existing bounded writer-residue grammar.
		// Interrupted removal can therefore be recovered without adopting it.
		var stage string
		for range 100 {
			stage, err = s.tempName(genRoot, ".stage-")
			if err != nil {
				return err
			}
			if _, err = s.lstat(stage); errors.Is(err, os.ErrNotExist) {
				break
			} else if err != nil {
				return err
			}
			stage = ""
		}
		if stage == "" {
			return ErrHistoryCapacity
		}
		// Rename failure may still have a physical effect. Retire this owner
		// on every subsequent error, including a failed directory flush.
		if err = s.rename(directory, stage); err == nil {
			err = s.flush(genRoot)
		}
		if err == nil {
			err = s.removeAll(stage)
		}
		if err == nil {
			err = s.flush(genRoot)
		}
		if err != nil {
			s.failure = err
			return err
		}
		return s.checkHistoryIdentity()
	}
	return ErrHistoryCapacity
}

func supersededFloors(old, current FloorSet) bool {
	return assertFloorAdvance(old, current) == nil && !floorSetEqual(old, current)
}

func archiveContained(old, current []rootArchiveEntry) bool {
	for _, a := range old {
		found := false
		for _, b := range current {
			if a.version == b.version && bytes.Equal(a.bytes, b.bytes) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func archivesEqual(a, b []rootArchiveEntry) bool {
	return len(a) == len(b) && archiveContained(a, b)
}
