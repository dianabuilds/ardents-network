package custody

import (
	"cmp"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
)

type floorDocument struct {
	Profile       string           `json:"profile"`
	SchemaVersion uint64           `json:"schema_version"`
	Floors        []authorityFloor `json:"floors"`
}

const maximumFloorBytes = 1 << 20

type authorityFloor struct {
	Environment  string        `json:"environment"`
	Network      string        `json:"network"`
	Root         string        `json:"root"`
	Kind         AuthorityKind `json:"kind"`
	IDCommitment string        `json:"id_commitment"`
	Generation   uint64        `json:"generation"`
	Revision     uint64        `json:"revision"`
	Watermarks   []Watermark   `json:"watermarks"`
}

func (vault *Vault) prepareFloor(state authorityState) error {
	if err := validateAuthorityState(state); err != nil {
		return err
	}
	return vault.checkFloorAdvance(state)
}

// The source was matched to the retained floor in this same locked operation.
// A replacement that does not grow fits without another history read.
func (vault *Vault) checkFloorGrowth(source, successor authorityState) error {
	current, err := marshalCanonical(floorFromState(source))
	if err != nil {
		return err
	}
	defer clear(current)
	next, err := marshalCanonical(floorFromState(successor))
	if err != nil {
		return err
	}
	defer clear(next)
	if len(next) <= len(current) {
		return nil
	}
	return vault.checkFloorAdvance(successor)
}

func (vault *Vault) checkFloorAdvance(state authorityState) error {
	floors, err := vault.readFloors()
	if err != nil {
		return err
	}
	return checkFloorCapacity(floors, state)
}

// Preflight consumes this operation's decoded snapshot. Never carry its
// decision across publication: advanceFloor reads the retained history again.
func checkFloorCapacity(floors []authorityFloor, state authorityState) error {
	_, raw, err := encodeFloorAdvance(floors, state)
	clear(raw)
	return err
}

func encodeFloorAdvance(floors []authorityFloor, state authorityState) ([]authorityFloor, []byte, error) {
	next := floorFromState(state)
	index, found := slices.BinarySearchFunc(floors, next, compareFloorBinding)
	if found {
		if !strictlyHigher(state, floors[index]) {
			return nil, nil, ErrInvalid
		}
		floors[index] = next
	} else {
		if len(floors) >= maximumVaultRecords {
			return nil, nil, ErrInvalid
		}
		floors = slices.Insert(floors, index, next)
	}
	raw, err := marshalCanonical(floorDocument{Profile: "ardents-authority-floor-v1", SchemaVersion: 1, Floors: floors})
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > maximumFloorBytes {
		clear(raw)
		return nil, nil, ErrInvalid
	}
	return floors, raw, nil
}

func (vault *Vault) advanceFloor(state authorityState) error {
	if err := vault.check(); err != nil {
		return err
	}
	floors, err := vault.readFloors()
	if err != nil {
		return err
	}
	floors, raw, err := encodeFloorAdvance(floors, state)
	if err != nil {
		return err
	}
	defer clear(raw)
	if err := vault.storage.directory(vault.root).writeAtomic(filepath.Base(vault.floors), raw); err != nil {
		return err
	}
	persisted, err := vault.readFloors()
	if err != nil {
		return err
	}
	if !equalFloors(persisted, floors) {
		return ErrInvalid
	}
	return nil
}

func (vault *Vault) matchesFloor(state authorityState) error {
	floors, err := vault.readFloors()
	if err != nil {
		return err
	}
	floor, found := floorFor(floors, state.Binding)
	if !found || !floorEqualsState(floor, state) {
		return ErrInvalid
	}
	return nil
}

func (vault *Vault) readFloors() ([]authorityFloor, error) {
	raw, err := vault.readVaultFile(vault.floors, maximumFloorBytes)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read authority floors: %w", err)
	}
	defer clear(raw)
	var document floorDocument
	if err := decodeCanonical(raw, &document, maximumFloorBytes); err != nil {
		return nil, ErrInvalid
	}
	if document.Profile != "ardents-authority-floor-v1" || document.SchemaVersion != 1 || len(document.Floors) > maximumVaultRecords {
		return nil, ErrInvalid
	}
	for index, floor := range document.Floors {
		if err := validateFloor(floor); err != nil {
			return nil, err
		}
		if index > 0 && compareFloorBinding(document.Floors[index-1], floor) >= 0 {
			return nil, ErrInvalid
		}
	}
	return document.Floors, nil
}

func floorFromState(state authorityState) authorityFloor {
	binding := state.Binding
	return authorityFloor{
		Environment:  hex.EncodeToString(binding.Environment[:]),
		Network:      hex.EncodeToString(binding.Network[:]),
		Root:         hex.EncodeToString(binding.Root[:]),
		Kind:         binding.Kind,
		IDCommitment: hex.EncodeToString(binding.IDCommitment[:]),
		Generation:   state.Generation, Revision: state.Revision, Watermarks: append([]Watermark(nil), state.Watermarks...),
	}
}

func floorFor(floors []authorityFloor, binding AuthorityBinding) (authorityFloor, bool) {
	if len(floors) == 0 {
		return authorityFloor{}, false
	}
	var environment, network, root, commitment [64]byte
	hex.Encode(environment[:], binding.Environment[:])
	hex.Encode(network[:], binding.Network[:])
	hex.Encode(root[:], binding.Root[:])
	hex.Encode(commitment[:], binding.IDCommitment[:])
	key := floorKey{environment[:], network[:], root[:], binding.Kind, commitment[:]}
	if order := key.compare(floors[0]); order <= 0 {
		if order == 0 {
			return floors[0], true
		}
		return authorityFloor{}, false
	}
	floors = floors[1:]
	index, found := sort.Find(len(floors), func(i int) int { return key.compare(floors[i]) })
	if !found {
		return authorityFloor{}, false
	}
	return floors[index], true
}

// Borrow canonical hex bytes for the duration of one comparison or search.
type floorKey struct {
	environment, network, root []byte
	kind                       AuthorityKind
	commitment                 []byte
}

// The binding fields are fixed-width canonical hex strings. Comparing them
// separately preserves the order of the original concatenated key.
func compareFloorBinding(a, b authorityFloor) int {
	key := floorKey{[]byte(a.Environment), []byte(a.Network), []byte(a.Root), a.Kind, []byte(a.IDCommitment)}
	return key.compare(b)
}

func (key floorKey) compare(f authorityFloor) int {
	return cmp.Or(compareHex(key.environment, f.Environment), compareHex(key.network, f.Network),
		compareHex(key.root, f.Root), cmp.Compare(key.kind, f.Kind), compareHex(key.commitment, f.IDCommitment))
}

// Keep the lookup key on the stack even when its fields exceed 32 bytes.
// Converting the full string to []byte for bytes.Compare allocates per probe.
func compareHex(key []byte, field string) int {
	if string(key) == field {
		return 0
	}
	for i, c := range key[:min(len(key), len(field))] {
		if c != field[i] {
			return cmp.Compare(c, field[i])
		}
	}
	return cmp.Compare(len(key), len(field))
}

func validateFloor(floor authorityFloor) error {
	for _, encoded := range []string{floor.Environment, floor.Network, floor.Root, floor.IDCommitment} {
		decoded, err := hex.DecodeString(encoded)
		if len(encoded) != 64 || err != nil || len(decoded) != 32 || hex.EncodeToString(decoded) != encoded {
			return ErrInvalid
		}
	}
	if (floor.Kind != AuthorityService && floor.Kind != AuthorityName && floor.Kind != AuthorityAdmission) || !validWatermarks(floor.Watermarks) {
		return ErrInvalid
	}
	return nil
}

func strictlyHigher(state authorityState, floor authorityFloor) bool {
	if state.Generation <= floor.Generation || state.Revision <= floor.Revision {
		return false
	}
	for _, previous := range floor.Watermarks {
		index := sort.Search(len(state.Watermarks), func(index int) bool { return state.Watermarks[index].Domain >= previous.Domain })
		if index == len(state.Watermarks) || state.Watermarks[index].Domain != previous.Domain || state.Watermarks[index].Value <= previous.Value {
			return false
		}
	}
	return true
}

func equalWatermarks(left, right []Watermark) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func equalFloors(left, right []authorityFloor) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index].Environment != right[index].Environment || left[index].Network != right[index].Network ||
			left[index].Root != right[index].Root || left[index].Kind != right[index].Kind ||
			left[index].IDCommitment != right[index].IDCommitment || left[index].Generation != right[index].Generation ||
			left[index].Revision != right[index].Revision || !equalWatermarks(left[index].Watermarks, right[index].Watermarks) {
			return false
		}
	}
	return true
}

func validWatermarks(watermarks []Watermark) bool {
	if len(watermarks) == 0 || len(watermarks) > maximumWatermarks {
		return false
	}
	for index, watermark := range watermarks {
		if len(watermark.Domain) == 0 || len(watermark.Domain) > maximumWatermarkDomainBytes || !isASCII(watermark.Domain) {
			return false
		}
		if index > 0 && watermarks[index-1].Domain >= watermark.Domain {
			return false
		}
	}
	return true
}
