//go:build !join_limits

package pairing

import (
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

type resultSetup struct{}

func (resultSetup) compatible(resultSetup) bool { return true }

func (resultSetup) limited() bool   { return false }
func (resultSetup) releaseResults() {}
func (resultSetup) sealLimits()     {}

func (resultSetup) decodeRequest(body []byte) (ardp.JoinRequest, error) {
	return ardp.DecodeJoinRequest(body)
}

func (s *joinSide) refusalBody() ([]byte, error) {
	return ardp.EncodeJoinResult(s.request.Nonce, ardp.JoinResult{Status: 1})
}

func (p *joinPair) runResults(sides [2]*joinSide, setup time.Time, timer *time.Timer) {
	p.runCreditResults(sides, setup, timer)
}
