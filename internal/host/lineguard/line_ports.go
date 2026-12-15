package lineguard

import "net"

// Ports holds exclusive connected packet descriptors. No port names a
// remote endpoint. The launcher creates a fresh set for one generation.
type Ports struct {
	Namespace            uint64
	Operator, Supervisor net.Conn
	Consumers            []net.Conn
}

func (p *Ports) Close() {
	if p.Operator != nil {
		_ = p.Operator.Close()
	}
	if p.Supervisor != nil {
		_ = p.Supervisor.Close()
	}
	for _, c := range p.Consumers {
		_ = c.Close()
	}
}
