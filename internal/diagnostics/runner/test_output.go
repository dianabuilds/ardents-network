//go:build linux

package runner

import (
	"encoding/json"
	"strings"
)

// Each pipe owns its assembly state. Both the key (from one bounded
// envelope) and the pending payload cost at most lineLimit bytes per slot.
const pendingOutputLimit = 32

type outputSource struct{ Package, Test string }
type testLines map[outputSource][]byte

func (lines testLines) accept(p *projection, body []byte) {
	var w struct {
		outputSource
		Action, Output string
	}
	if err := json.Unmarshal(body, &w); err != nil {
		// A corrupt envelope may have lost the middle of any pending line.
		if body[0] == '{' && !json.Valid(body) {
			lines.finishAll(p)
		}
	} else {
		switch w.Action {
		case "output":
			for part := range strings.SplitAfterSeq(w.Output, "\n") {
				if part != "" {
					lines.appendPart(p, w.outputSource, part)
				}
			}
			return
		case "pass", "skip", "fail":
			for key := range lines {
				if key.Package == w.Package && (w.Test == "" || key.Test == w.Test) {
					lines.finish(p, key)
				}
			}
		}
	}
	p.line(body)
}

func (lines testLines) appendPart(p *projection, key outputSource, part string) {
	line, pending := lines[key]
	end := strings.HasSuffix(part, "\n")
	if pending && line == nil {
		// Already counted. Never project a suffix of an oversized line.
		if end {
			delete(lines, key)
		}
		return
	}
	if len(line)+len(part) > lineLimit {
		p.oversized()
		if end {
			delete(lines, key)
		} else {
			lines[key] = nil
		}
		return
	}
	if end {
		delete(lines, key)
		p.line(append(line, part...))
		return
	}
	if !pending {
		if len(lines) >= pendingOutputLimit {
			p.oversized()
			return
		}
		line = make([]byte, 0, lineLimit)
	}
	lines[key] = append(line, part...)
}

// Like a direct pipe, a test may end without a final newline. Let the
// ordinary decoder distinguish complete records, truncated JSON and text.
func (lines testLines) finish(p *projection, key outputSource) {
	if line := lines[key]; line != nil {
		p.line(line)
	}
	delete(lines, key)
}

func (lines testLines) finishAll(p *projection) {
	for key := range lines {
		lines.finish(p, key)
	}
}

func (p *projection) oversized() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.summary.OversizedLines++
	p.summary.CaptureIncomplete = true
}
