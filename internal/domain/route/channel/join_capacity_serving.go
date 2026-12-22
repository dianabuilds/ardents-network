//go:build !join_limits

package channel

import (
	"io"
	"net"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// The serving edition retains its original selected-output accounting.
type joinCapacity struct{}

func (joinCapacity) creditDeadline(l *Lane) time.Time { return l.end }

func (*Lane) waitEnclosingCredit(int) error { return nil }

func (joinCapacity) setupLane(*Lane) bool            { return false }
func (joinCapacity) ownsOutput(*Lane, uint8) bool    { return false }
func (joinCapacity) currentSetup(*Lane, uint8) error { return nil }
func (joinCapacity) finishSetupOutput(*Lane, bool)   {}

func (joinCapacity) openingFinished(*Lane, bool) {}

func (joinCapacity) ownsChild(*Lane) bool { return false }

func (joinCapacity) reserved() uint64      { return 0 }
func (joinCapacity) stockCount() uint32    { return 0 }
func (joinCapacity) pendingOutput() uint64 { return 0 }

func (joinCapacity) enclosingOutput(*Lane) []byte           { return nil }
func (joinCapacity) nestedLane(*Lane) bool                  { return false }
func (joinCapacity) undoNestedControl(*Lane, uint8, uint64) {}
func (joinCapacity) convertNested(*Lane, uint32, uint8, uint64, bool, uint64) (bool, error) {
	return false, nil
}

// Serving Forwarders consume a byte stream. They reserve no boundary
// index and keep the original short-read and credit behavior.
type relayInput struct{}

type relayProfile struct{}

func prepareRelay(bool, net.Conn) relayProfile                { return relayProfile{} }
func (*Session) reserveRelayLocked([]byte) (relayInput, bool) { return relayInput{}, true }
func (relayInput) enabled() bool                              { return false }
func (relayInput) fits(int) bool                              { return true }
func (relayInput) publish(int)                                {}
func (relayInput) take(_ int, width int) int                  { return width }
func (relayInput) retire(*Session)                            {}
func (*Lane) relayBodies(io.Reader) (bool, error)             { return false, nil }

func (*Lane) PreserveWholeWrites() {}

func (joinCapacity) parentControlOutput(*Lane, ardp.Frame) bool { return false }
func (joinCapacity) siblingOutput(*Lane, uint8) bool            { return false }
