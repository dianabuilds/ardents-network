package systemd

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/dianabuilds/ardents-network/internal/host/systemd/observation"
)

// ServiceObservation is detached complete fixed-unit data. Installation must
// match its own generation, expected protection and original native invocation.
type ServiceObservation struct {
	Unit, Service observation.Properties
}

// ServiceReference owns an independently authenticated read-only connection.
// It exposes no load, reference, reload, start, stop, selector or reconnect.
type ServiceReference struct{ original *serviceReference }

type serviceReference struct {
	reference *managerReference
	role      string
	once      sync.Once
	closeErr  error
}

// OpenServiceReference binds the original manager connection. Repair
// reads the fixed unit under both history leases, before any change to a fence.
func OpenServiceReference(ctx context.Context, role string) (*ServiceReference, error) {
	if ctx == nil {
		return nil, ErrInput
	}
	var reply managerUnitReply
	switch role {
	case "source":
		reply = sourceUnitReply
	case "forwarding":
		reply = forwardingUnitReply
	case "join":
		reply = joinUnitReply
	case "introduction":
		reply = introductionUnitReply
	case "descriptor":
		reply = descriptorUnitReply
	default:
		return nil, ErrInput
	}
	r, err := openManagerReference(ctx, reply)
	if r == nil {
		return nil, err
	}
	return &ServiceReference{original: &serviceReference{reference: r, role: role}}, err
}

func (r *managerReference) loadedServiceObservation(role string) (result ServiceObservation, err error) {
	if err = r.begin(); err != nil {
		return result, err
	}
	defer r.uses.Done()
	r.ioMu.Lock()
	defer r.ioMu.Unlock()
	ctx, cancel := context.WithTimeout(r.original, 3*time.Second)
	defer cancel()
	defer func() {
		err = r.managerResult(err, ctx)
		if err != nil {
			result = ServiceObservation{}
		}
	}()
	if err = r.local(); err != nil {
		return result, err
	}
	if !r.client.bus.Connected() {
		return result, r.unavailable()
	}
	err = r.client.observeRequests(ctx, func(ctx context.Context) error {
		if err = r.client.sameOwner(ctx, r.client.manager); err != nil {
			return err
		}
		unit, service, err := r.loadedServiceProperties(ctx, role)
		if err != nil {
			return err
		}
		result.Unit, result.Service = unit, service
		if err = r.client.sameOwner(ctx, r.client.manager); err != nil {
			return err
		}
		if err = r.local(); err != nil {
			return err
		}
		if err = r.client.transport.socket.SetDeadline(time.Time{}); err != nil {
			return err
		}
		return nil
	})
	return result, err
}

func (r *managerReference) loadedServiceProperties(ctx context.Context, role string) (observation.Properties, observation.Properties, error) {
	call, err := r.client.call(ctx, "/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager.GetUnit", "ardents-"+role+".service")
	if err != nil {
		return nil, nil, err
	}
	if len(call.Body) != 1 {
		return nil, nil, ErrObservation
	}
	object, ok := call.Body[0].(dbus.ObjectPath)
	if !ok || string(object) != r.client.transport.unitReply.object() {
		return nil, nil, ErrObservation
	}
	var properties [2]observation.Properties
	for i, iface := range []string{"Unit", "Service"} {
		call, err := r.client.call(ctx, string(object), "org.freedesktop.DBus.Properties.GetAll", "org.freedesktop.systemd1."+iface)
		if err != nil {
			return nil, nil, err
		}
		properties[i], err = startupProperties(call)
		if err != nil {
			return nil, nil, err
		}
	}
	return properties[0], properties[1], nil
}

func (s *ServiceReference) Observe() (ServiceObservation, error) {
	if s == nil || s.original == nil || s.original.reference == nil {
		return ServiceObservation{}, ErrInput
	}
	return s.original.reference.loadedServiceObservation(s.original.role)
}

func (s *ServiceReference) Close() error {
	if s == nil || s.original == nil || s.original.reference == nil {
		return nil
	}
	o := s.original
	o.once.Do(func() { o.closeErr = errors.Join(o.reference.close(), o.reference.original.Err()) })
	return o.closeErr
}
