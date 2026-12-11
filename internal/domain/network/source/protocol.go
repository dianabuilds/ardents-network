package source

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const maximumPayloadBytes = 1 << 20

const (
	latestOpcode        = byte(1)
	byDigestOpcode      = byte(2)
	historyOpcode       = byte(3)
	latestProfileOpcode = byte(4)
	okStatus            = byte(0)
	notFoundStatus      = byte(1)
	busyStatus          = byte(2)
	badStatus           = byte(3)
	internalStatus      = byte(4)
)

// NetworkDigest binds a private Source request to one selected Network ID.
func NetworkDigest(networkID [32]byte) [32]byte {
	prefix := []byte("ardents-h3-network-id-v1\x00")
	return sha256.Sum256(append(prefix, networkID[:]...))
}

// Message is one exact acquisition request or bounded terminal response.
// Requests set Operation, NetworkDigest, ObjectDigest, and MaterialIndex and
// leave response fields empty. Responses set Status and, only for OK, an
// ObjectDigest plus an owned Payload of at most maximumPayloadBytes. Protocol
// readers and writers reject mixed variants, unknown strings, and indices at
// or above 64; a zero Message is invalid in either direction.
type Message struct {
	Operation     string
	NetworkDigest [32]byte
	ObjectDigest  [32]byte
	MaterialIndex uint32
	Status        string
	Payload       []byte
}

func readRequest(reader io.Reader) (Message, error) {
	var raw [77]byte
	if _, err := io.ReadFull(reader, raw[:]); err != nil {
		return Message{}, err
	}
	if string(raw[:8]) != "ARDH3Q1\x00" {
		return Message{}, errors.New("distribution request framing is invalid")
	}
	request := Message{Operation: operationName(raw[8])}
	copy(request.NetworkDigest[:], raw[9:41])
	copy(request.ObjectDigest[:], raw[41:73])
	request.MaterialIndex = binary.BigEndian.Uint32(raw[73:77])
	if request.Operation == "" || request.MaterialIndex >= 64 {
		return Message{}, errors.New("distribution request selector is invalid")
	}
	if isLatest(request.Operation) && request.ObjectDigest != [32]byte{} {
		return Message{}, errors.New("latest request digest is not zero")
	}
	if !isLatest(request.Operation) && request.ObjectDigest == [32]byte{} {
		return Message{}, errors.New("by-digest request digest is zero")
	}
	return request, nil
}

func writeRequest(writer io.Writer, request Message) error {
	opcode := operationCode(request.Operation)
	if opcode == 0 || request.MaterialIndex >= 64 || request.Status != "" || len(request.Payload) != 0 ||
		(isLatest(request.Operation) && request.ObjectDigest != [32]byte{}) ||
		(!isLatest(request.Operation) && request.ObjectDigest == [32]byte{}) {
		return errors.New("distribution request is invalid")
	}
	var raw [77]byte
	copy(raw[:8], "ARDH3Q1\x00")
	raw[8] = opcode
	copy(raw[9:41], request.NetworkDigest[:])
	copy(raw[41:73], request.ObjectDigest[:])
	binary.BigEndian.PutUint32(raw[73:77], request.MaterialIndex)
	count, err := writer.Write(raw[:])
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if count != len(raw) {
		return fmt.Errorf("%w: %w", ErrUnavailable, io.ErrShortWrite)
	}
	return nil
}

func readResponse(reader io.Reader) (Message, error) {
	var header [45]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return Message{}, err
	}
	status := statusName(header[8])
	if string(header[:8]) != "ARDH3S1\x00" || status == "" {
		return Message{}, errors.New("distribution response framing is invalid")
	}
	response := Message{Status: status}
	copy(response.ObjectDigest[:], header[9:41])
	length := binary.BigEndian.Uint32(header[41:45])
	if status != "ok" {
		if response.ObjectDigest != [32]byte{} || length != 0 {
			return Message{}, errors.New("non-OK distribution response carries an object")
		}
		return response, nil
	}
	if response.ObjectDigest == [32]byte{} || length == 0 || length > maximumPayloadBytes {
		return Message{}, errors.New("OK distribution response object is invalid")
	}
	response.Payload = make([]byte, length)
	if _, err := io.ReadFull(reader, response.Payload); err != nil {
		response.Payload = nil
		return response, err
	}
	return response, nil
}

func writeResponse(writer io.Writer, response Message) error {
	status := statusCode(response.Status)
	if status > internalStatus || statusName(status) == "" ||
		response.Operation != "" || response.NetworkDigest != [32]byte{} || response.MaterialIndex != 0 {
		return errors.New("distribution response status is invalid")
	}
	if response.Status != "ok" && (response.ObjectDigest != [32]byte{} || len(response.Payload) != 0) {
		return errors.New("non-OK distribution response carries an object")
	}
	var header [45]byte
	copy(header[:8], "ARDH3S1\x00")
	header[8] = status
	if response.Status == "ok" {
		if response.ObjectDigest == [32]byte{} || len(response.Payload) == 0 || len(response.Payload) > maximumPayloadBytes {
			return errors.New("OK distribution response object is invalid")
		}
		copy(header[9:41], response.ObjectDigest[:])
		binary.BigEndian.PutUint32(header[41:45], uint32(len(response.Payload)))
	}
	if _, err := writer.Write(header[:]); err != nil {
		return err
	}
	if response.Status == "ok" {
		_, err := writer.Write(response.Payload)
		return err
	}
	return nil
}

func isLatest(operation string) bool { return operation == "latest" || operation == "latest-profile" }

func operationCode(value string) byte {
	if value == "latest-profile" {
		return latestProfileOpcode
	}
	if value == "latest" {
		return latestOpcode
	}
	if value == "history" {
		return historyOpcode
	}
	if value == "by-digest" {
		return byDigestOpcode
	}
	return 0
}

func operationName(value byte) string {
	if value == latestProfileOpcode {
		return "latest-profile"
	}
	if value == latestOpcode {
		return "latest"
	}
	if value == historyOpcode {
		return "history"
	}
	if value == byDigestOpcode {
		return "by-digest"
	}
	return ""
}

func statusCode(value string) byte {
	switch value {
	case "ok":
		return okStatus
	case "not-found":
		return notFoundStatus
	case "busy":
		return busyStatus
	case "bad-request":
		return badStatus
	case "internal":
		return internalStatus
	default:
		return 255
	}
}

func statusName(value byte) string {
	switch value {
	case okStatus:
		return "ok"
	case notFoundStatus:
		return "not-found"
	case busyStatus:
		return "busy"
	case badStatus:
		return "bad-request"
	case internalStatus:
		return "internal"
	default:
		return ""
	}
}
