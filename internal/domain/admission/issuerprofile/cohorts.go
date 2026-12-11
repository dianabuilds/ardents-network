package issuerprofile

import (
	"crypto/sha256"
	"math"
	"time"
)

// Key is one exact public class/hour key, never a signing key.
type Key struct {
	Window uint64
	Class  uint8
	SPKI   []byte
}

// ValidateCohorts checks the complete ordered inventory for one selected interval.
// Every class/hour has one distinct canonical public key; this conveys no quota
// or State authority.
func ValidateCohorts(startTime, endTime time.Time, keys []Key) error {
	return validateCohorts(startTime, endTime, keys, 3600, true)
}

// ValidateShortCohorts checks the initial common half-hour schedule of a delegated duty.
func ValidateShortCohorts(startTime, endTime time.Time, keys []Key) error {
	return validateCohorts(startTime, endTime, keys, 1800, false)
}

func validateCohorts(startTime, endTime time.Time, keys []Key, seconds int64, aligned bool) error {
	start, end := startTime.Unix(), endTime.Unix()
	if start < 0 || start > math.MaxInt64-21600 || aligned && start%seconds != 0 || end <= start || end-start > 6*seconds || (end-start)%seconds != 0 || startTime.Nanosecond() != 0 || endTime.Nanosecond() != 0 || len(keys) != int((end-start)/seconds)*3 {
		return ErrInvalid
	}
	seen := map[[32]byte]bool{}
	for i, key := range keys {
		if key.Window != uint64(start)+uint64(i/3)*uint64(seconds) || key.Class != uint8(i%3+1) {
			return ErrInvalid
		}
		if _, err := ParseKey(key.SPKI); err != nil {
			return ErrInvalid
		}
		// A dedicated key cannot be reused across class/hour cohorts.
		id := sha256.Sum256(key.SPKI)
		if seen[id] {
			return ErrInvalid
		}
		seen[id] = true
	}
	return nil
}

func cloneKeys(keys []Key) []Key {
	result := make([]Key, len(keys))
	for i, k := range keys {
		result[i] = k
		result[i].SPKI = append([]byte(nil), k.SPKI...)
	}
	return result
}
