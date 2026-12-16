package ardp

import (
	"bytes"
	"testing"
)

func TestHolderIssuerFrame(t *testing.T) {
	var frame IssuerFrame
	nonce := [32]byte{7}
	if len(frame) != 16400 || cap(frame.RequestBuffer()) != 16351 {
		t.Fatal("unexpected holder frame capacity")
	}
	for _, size := range []int{1, 16351} {
		for i := range frame {
			frame[i] = 0xff
		}
		batch := bytes.Repeat([]byte{9}, size)
		copy(frame.RequestBuffer(), batch)
		var sent bytes.Buffer
		if err := frame.WriteRequest(&sent, nonce, size); err != nil {
			t.Fatal(err)
		}
		body := make([]byte, 16384)
		body[0] = 1
		copy(body[1:], nonce[:])
		copy(body[33:], batch)
		want, err := EncodeFrame(Frame{Kind: KindOperation, Body: body})
		if err != nil || !bytes.Equal(sent.Bytes(), want) {
			t.Fatal("holder changed operation or padding", err)
		}
	}
	var refused bytes.Buffer
	for _, size := range []int{-1, 0, 16352} {
		if frame.WriteRequest(&refused, nonce, size) == nil {
			t.Fatal("invalid batch size accepted")
		}
	}
	if frame.WriteRequest(&refused, [32]byte{}, 1) == nil || refused.Len() != 0 {
		t.Fatal("invalid request emitted bytes")
	}
	payload := bytes.Repeat([]byte{3}, 16347)
	body, err := EncodeIssuerResult(nonce, 2, payload)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := EncodeFrame(Frame{Kind: KindResult, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	status, got, err := frame.ReadResult(bytes.NewReader(raw), nonce)
	if err != nil || status != 2 || !bytes.Equal(got, payload) || cap(got) != 16347 || &got[0] != &frame[53] {
		t.Fatal("result must borrow the original frame", err)
	}
	for _, offset := range []int{6, 7, 11, 15, 16} {
		bad := bytes.Clone(raw)
		bad[offset] ^= 1
		if _, got, err := frame.ReadResult(bytes.NewReader(bad), nonce); err == nil || got != nil {
			t.Fatal("accepted invalid issuer response", offset)
		}
	}
	for _, size := range []int{15, len(raw) - 1} {
		if _, got, err := frame.ReadResult(bytes.NewReader(raw[:size]), nonce); err == nil || got != nil {
			t.Fatal("exposed a partial result")
		}
	}
}

func TestIssuerEnvelopeFixedWidthsAndNonce(t *testing.T) {
	nonce := [32]byte{7}
	batch := []byte("opaque admission batch")
	body, err := EncodeIssuerRequest(nonce, batch)
	if err != nil || len(body) != 16384 || body[0] != 1 || !bytes.Equal(body[1:33], nonce[:]) || !bytes.Equal(body[33:33+len(batch)], batch) {
		t.Fatal("request envelope changed", err)
	}
	for _, value := range body[33+len(batch):] {
		if value != 0 {
			t.Fatal("request padding was not zero")
		}
	}
	actual, padded, err := DecodeIssuerRequest(body)
	if err != nil || actual != nonce || len(padded) != 16351 {
		t.Fatal("request envelope refused", err)
	}
	for _, invalid := range [][]byte{body[:16383], append(bytes.Clone(body), 0), make([]byte, 16384)} {
		if _, _, err := DecodeIssuerRequest(invalid); err == nil {
			t.Fatal("invalid operation accepted")
		}
	}
	payload := bytes.Repeat([]byte{3}, 16347)
	result, err := EncodeIssuerResult(nonce, 2, payload)
	if err != nil || len(result) != 16384 || !bytes.Equal(result[33:37], []byte{0, 0, 63, 219}) {
		t.Fatal("result envelope length changed", err)
	}
	status, decoded, err := DecodeIssuerResult(result, nonce)
	if err != nil || status != 2 || !bytes.Equal(decoded, payload) {
		t.Fatal("result payload changed", err)
	}
	for _, mutation := range []string{"nonce", "status", "length"} {
		invalid := bytes.Clone(result)
		switch mutation {
		case "nonce":
			invalid[0]++
		case "status":
			invalid[32] = 5
		case "length":
			invalid[36]--
		}
		if _, _, err := DecodeIssuerResult(invalid, nonce); err == nil {
			t.Fatal("invalid result accepted", mutation)
		}
	}
}
