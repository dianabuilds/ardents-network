//go:build connection_limits

package connection

import (
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// limitedRecordForWire maps one authenticated v4 Stream record to the
// decoded boundary consumed by the limited ledger. Ordinary kind-5 reports
// use the three-u64 body; Terminal receipt and confirmation remain terminal
// acknowledgements with their own exact offset.
func limitedRecordForWire(record wire.StreamRecord) (transfer.LimitedRecord, error) {
	switch {
	case record.Data != nil && record.Acknowledgement == nil && record.Terminal == nil:
		return transfer.LimitedRecord{Data: record.Data}, nil
	case record.Data == nil && record.Acknowledgement != nil && record.Terminal == nil:
		ack := *record.Acknowledgement
		if ack.Terminal {
			if ack.Limit != 0 {
				return transfer.LimitedRecord{}, errors.Join(transfer.ErrIntegrity, errors.New("limited wire terminal receipt carries a limit"))
			}
			return transfer.LimitedRecord{Receipt: &ack}, nil
		}
		if ack.TerminalConfirmation {
			return transfer.LimitedRecord{}, errors.Join(transfer.ErrIntegrity, errors.New("limited wire report is a terminal confirmation"))
		}
		return transfer.LimitedRecord{Report: &transfer.LimitReport{
			Generation: ack.AttachmentGeneration, Retained: ack.Offset, Limit: ack.Limit,
		}}, nil
	case record.Data == nil && record.Acknowledgement == nil && record.Terminal != nil:
		return transfer.LimitedRecord{Terminal: record.Terminal}, nil
	default:
		return transfer.LimitedRecord{}, errors.Join(transfer.ErrIntegrity, errors.New("limited wire record has no single stream kind"))
	}
}

// limitedWireRecord encodes one admitted limited record in the current v4
// edition. Reports become the 24-byte three-u64 ordinary ACK.
func limitedWireRecord(record transfer.LimitedRecord) (wire.Record, error) {
	count := 0
	if record.Data != nil {
		count++
	}
	if record.Report != nil {
		count++
	}
	if record.Terminal != nil {
		count++
	}
	if record.Receipt != nil {
		count++
	}
	if count != 1 {
		return wire.Record{}, errors.Join(transfer.ErrIntegrity, errors.New("limited record has no single kind"))
	}
	switch {
	case record.Data != nil:
		return wire.Record{Data: record.Data}, nil
	case record.Report != nil:
		report := record.Report
		if report.Generation == 0 || report.Retained > report.Limit {
			return wire.Record{}, errors.Join(transfer.ErrIntegrity, errors.New("limited report pair is invalid"))
		}
		return wire.Record{Acknowledgement: &wire.Acknowledgement{
			AttachmentGeneration: report.Generation, Offset: report.Retained, Limit: report.Limit,
		}}, nil
	case record.Terminal != nil:
		return wire.Record{Terminal: record.Terminal}, nil
	default:
		receipt := record.Receipt
		if !receipt.Terminal || receipt.Limit != 0 {
			return wire.Record{}, errors.Join(transfer.ErrIntegrity, errors.New("limited terminal receipt is invalid"))
		}
		value := *receipt
		return wire.Record{Acknowledgement: &value}, nil
	}
}
