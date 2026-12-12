package role

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// PermissionProof binds the retained Endpoint intent to this role TLS channel.
type PermissionProof func([32]byte) ([]byte, error)

// PermissionDecision charges and signs at the enrolled authorization role.
type PermissionDecision func(context.Context, []byte, [32]byte) ([]byte, error)

const (
	permissionProofBytes   = 286
	activationReceiptBytes = 208
	shortPermissionBytes   = 237
	permissionRequestFrame = 4096
	permissionResultFrame  = 16384
)

func permissionEnvelope(kind uint8, raw []byte) (ardp.Frame, error) {
	size := permissionRequestFrame
	if kind == ardp.KindResult {
		size = permissionResultFrame
	}
	if !permissionSize(kind, len(raw)) {
		return ardp.Frame{}, errors.New("invalid Permission operation size")
	}
	body := make([]byte, size)
	binary.BigEndian.PutUint16(body, uint16(len(raw)))
	copy(body[2:], raw)
	return ardp.Frame{Kind: kind, Body: body}, nil
}

func permissionSize(kind uint8, n int) bool {
	return kind == ardp.KindOperation && n == permissionProofBytes || kind == ardp.KindResult && (n == activationReceiptBytes || n == shortPermissionBytes)
}

func readPermissionFrame(c net.Conn, kind uint8) ([]byte, error) {
	frame, err := ardp.ReadFrame(c)
	if err != nil {
		return nil, err
	}
	defer clear(frame.Body)
	size := permissionRequestFrame
	if kind == ardp.KindResult {
		size = permissionResultFrame
	}
	if frame.Lane != 0 || frame.Kind != kind || len(frame.Body) != size {
		return nil, errors.New("unexpected Permission frame")
	}
	n := int(binary.BigEndian.Uint16(frame.Body))
	if !permissionSize(kind, n) || len(bytes.Trim(frame.Body[2+n:], "\x00")) != 0 {
		return nil, errors.New("invalid padded Permission frame")
	}
	return bytes.Clone(frame.Body[2 : 2+n]), nil
}

func sendPermissionFrame(c net.Conn, kind uint8, raw []byte) error {
	frame, err := permissionEnvelope(kind, raw)
	if err != nil {
		return err
	}
	defer clear(frame.Body)
	return ardp.WriteFrame(c, frame)
}

func finishPermissionExchange(conn net.Conn) error {
	writer, ok := conn.(interface{ CloseWrite() error })
	if !ok {
		return errors.New("Permission role TLS half-close unavailable")
	}
	if err := writer.CloseWrite(); err != nil {
		return err
	}
	var extra [1]byte
	n, err := conn.Read(extra[:])
	if n != 0 || err != io.EOF {
		return errors.Join(errors.New("Permission role peer termination required"), err)
	}
	return nil
}

// RequestPermission runs one exchange on the original role TLS channel.
func RequestPermission(conn net.Conn, hello ardp.Hello, prove PermissionProof, check func() error) ([]byte, error) {
	if conn == nil || hello.Purpose != ardp.PurposeAuthorization || prove == nil || check == nil {
		return nil, errors.New("Permission channel unavailable")
	}
	if err := check(); err != nil {
		return nil, err
	}
	binding, err := Binding(conn, hello)
	if err != nil {
		return nil, err
	}
	raw, err := prove(binding)
	defer clear(raw)
	if err = errors.Join(err, check()); err != nil {
		return nil, err
	}
	if err := sendPermissionFrame(conn, ardp.KindOperation, raw); err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	result, err := readPermissionFrame(conn, ardp.KindResult)
	if err == nil {
		err = finishPermissionExchange(conn)
	}
	if err = errors.Join(err, check()); err != nil {
		clear(result)
		return nil, err
	}
	return result, nil
}

// ServePermission handles one bounded operation on an admitted terminal lane.
// Its caller owns the selected verifier slot, cancellation, deadlines and join.
func ServePermission(ctx context.Context, conn net.Conn, hello ardp.Hello, decide PermissionDecision, check func() error) error {
	if ctx == nil || conn == nil || hello.Purpose != ardp.PurposeAuthorization || decide == nil || check == nil {
		return errors.New("Permission role unavailable")
	}
	ctx, cancel := context.WithDeadline(ctx, hello.Deadline)
	defer cancel()
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { defer close(interrupted); _ = conn.SetDeadline(time.Now()) })
	defer func() {
		if !stop() {
			<-interrupted
		}
	}()
	current := func() error { return errors.Join(ctx.Err(), check()) }
	if err := current(); err != nil {
		return err
	}
	binding, err := Binding(conn, hello)
	if err != nil {
		return err
	}
	raw, err := readPermissionFrame(conn, ardp.KindOperation)
	defer clear(raw)
	if err = errors.Join(err, current()); err != nil {
		return err
	}
	result, err := decide(ctx, raw, binding)
	defer clear(result)
	if err = errors.Join(err, current()); err != nil {
		return err
	}
	if err := sendPermissionFrame(conn, ardp.KindResult, result); err != nil {
		return err
	}
	return errors.Join(finishPermissionExchange(conn), current())
}
