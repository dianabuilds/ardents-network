package lineguard

import (
	"encoding/binary"
	"syscall"
)

type meter struct{ limit, used uint64 }

// Only the two original, preinstalled quota/counter pairs are eligible.
// A partial dump or more than one rule per meter is ambiguous.
func lineMeters() ([2]meter, error) {
	var out [2]meter
	fd, err := submit(nfMessage(0xa07, 0x301, 7, nil))
	if err != nil {
		return out, err
	}
	defer syscall.Close(fd)
	for range 16 {
		replies, e := messages(fd)
		if e != nil {
			return out, e
		}
		for i, r := range replies {
			if r.Header.Seq != 7 || r.Header.Flags&16 != 0 {
				return out, errUnavailable
			}
			if r.Header.Type == syscall.NLMSG_DONE {
				if i != len(replies)-1 || len(r.Data) != 4 || binary.NativeEndian.Uint32(r.Data) != 0 || out[0].limit == 0 || out[1].limit == 0 {
					return out, errUnavailable
				}
				return out, nil
			}
			if r.Header.Type != 0xa06 || len(r.Data) < 4 || r.Data[0] != 5 {
				return out, errUnavailable
			}
			if err := parseMeter(r.Data[4:], &out); err != nil {
				return out, err
			}
		}
	}
	return out, errUnavailable
}

func walkFields(b []byte, visit func(uint16, []byte) error) error {
	for len(b) > 0 {
		if len(b) < 4 {
			return errUnavailable
		}
		size := int(binary.NativeEndian.Uint16(b))
		step := (size + 3) &^ 3
		if size < 4 || step > len(b) {
			return errUnavailable
		}
		if err := visit(binary.NativeEndian.Uint16(b[2:])&0x3fff, b[4:size]); err != nil {
			return err
		}
		b = b[step:]
	}
	return nil
}
func fields(b []byte) (map[uint16][]byte, error) {
	m := make(map[uint16][]byte)
	err := walkFields(b, func(k uint16, v []byte) error {
		if _, exists := m[k]; exists || len(m) >= 32 {
			return errUnavailable
		}
		m[k] = v
		return nil
	})
	return m, err
}

func parseMeter(b []byte, out *[2]meter) error {
	rule, e := fields(b)
	if e != nil {
		return e
	}
	if string(rule[1]) != "line\x00" {
		return nil
	}
	var index int
	switch string(rule[2]) {
	case "work\x00":
		index = 0
	case "terminal\x00":
		index = 1
	default:
		return nil
	}
	if out[index].limit != 0 {
		return errUnavailable
	}
	var m meter
	counted, accepted, depleted := false, false, false
	err := walkFields(rule[4], func(k uint16, data []byte) error {
		expr, err := fields(data)
		if err != nil || k != 1 {
			return errUnavailable
		}
		args, err := fields(expr[2])
		if err != nil {
			return err
		}
		switch string(expr[1]) {
		case "quota\x00":
			if m.limit != 0 || len(args[1]) != 8 || len(args[2]) != 4 || binary.BigEndian.Uint32(args[2])&^2 != 0 {
				return errUnavailable
			}
			// NFT_QUOTA_F_DEPLETED is independent of the accepted-byte
			// counter. The rejected packet does not increment that counter.
			depleted = binary.BigEndian.Uint32(args[2]) == 2
			m.limit = binary.BigEndian.Uint64(args[1])
			if m.limit == 0 {
				return errUnavailable
			}
		case "counter\x00":
			if m.limit == 0 || counted || len(args[1]) != 8 {
				return errUnavailable
			}
			m.used = binary.BigEndian.Uint64(args[1])
			counted = true
		case "immediate\x00":
			value, err := fields(args[2])
			if err != nil || len(value) != 1 || len(args) != 2 || len(args[1]) != 4 || binary.BigEndian.Uint32(args[1]) != 0 {
				return errUnavailable
			}
			verdict, err := fields(value[2])
			if err != nil || len(verdict) != 1 || len(verdict[1]) != 4 || binary.BigEndian.Uint32(verdict[1]) != 1 || !counted || accepted {
				return errUnavailable
			}
			accepted = true
		default:
			if m.limit != 0 {
				return errUnavailable
			}
		}
		return nil
	})
	if err != nil || !accepted || m.used > m.limit || depleted && m.used < m.limit {
		return errUnavailable
	}
	out[index] = m
	return nil
}
