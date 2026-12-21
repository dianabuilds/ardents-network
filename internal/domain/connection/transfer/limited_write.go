//go:build connection_limits

package transfer

// LimitedWrite lends a private snapshot to one physical writer through
// Finish. A concurrent ACK may already have released the replay slots.
type LimitedWrite struct {
	Record  LimitedRecord
	data    *dataWrite
	control *terminalWrite
	payload []byte
}

// Admit is the physical writer fence. No caller may preview a record
// through this method. Nil means subscribe without taking a writer turn.
func (f *LimitedFlow) Admit() (*LimitedWrite, error) {
	if f.active != nil {
		return nil, ErrIntegrity
	}
	s := f.state
	report, err := f.nextReport()
	if err != nil {
		return nil, err
	}
	initial := f.published.Generation != s.Generation()
	if !initial && (f.confirmation != nil || f.peer.Generation != s.Generation()) {
		return nil, nil
	}
	dataEnd := min(s.send.end, f.peer.Limit)
	dataReady := s.send.next < dataEnd
	pending := f.published != report
	w := new(LimitedWrite)
	switch {
	case initial || pending && (!s.lastWasDataACK || !dataReady):
		w.Record.Report = &report
		f.published = report
		s.lastWasDataACK = true
	case dataReady:
		capBytes := min(uint64(s.send.dataLimit), dataEnd-s.send.next)
		data, ticket, err := s.send.beginWrite(int(capBytes), nil)
		if err != nil {
			return nil, err
		}
		w.Record.Data, w.data, w.payload = data, ticket, data.Payload
		s.lastWasDataACK = false
	default:
		t, err := s.terminal.beginWrite(s.send.next, s.receive.next, 0)
		if err != nil || t == nil {
			return nil, err
		}
		w.control = t
		w.Record.Terminal, w.Record.Receipt = t.record.Terminal, t.record.Acknowledgement
		s.lastWasDataACK = false
	}
	f.active = w
	return w, nil
}

func (f *LimitedFlow) Finish(w *LimitedWrite, physicalErr error) error {
	if w == nil || f.active != w {
		return ErrIntegrity
	}
	f.active = nil
	if w.data != nil {
		clear(w.payload)
		_, err := f.state.send.finishWrite(w.data, physicalErr)
		return err
	}
	if w.control != nil {
		_, err := f.state.terminal.finishWrite(w.control, physicalErr)
		return err
	}
	// Admission is irrevocable even on ambiguous completion.
	return physicalErr
}
