package quota

// dutyWindow indexes committed debit counts by their recorded second. The
// ledger serializes access and rejects rollback before observing this index.
type dutyWindow struct {
	total  uint64
	debits []dutyDebit
}

type dutyDebit struct {
	at    uint64
	count uint64
}

func (w *dutyWindow) usedAt(now uint64) uint64 {
	for len(w.debits) != 0 && now-w.debits[0].at >= issuerDutyWindowSeconds {
		w.total -= w.debits[0].count
		w.debits = w.debits[1:]
	}
	return w.total
}

func (w *dutyWindow) add(at, count uint64) {
	w.total += count
	if last := len(w.debits) - 1; last >= 0 && w.debits[last].at == at {
		w.debits[last].count += count
		return
	}
	w.debits = append(w.debits, dutyDebit{at: at, count: count})
}
