package ed25519key

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"strings"
	"testing"
)

func TestPKCS8EncodingAndOwnership(t *testing.T) {
	for n := 0; n < 32; n++ {
		seed := bytes.Repeat([]byte{byte(n)}, ed25519.SeedSize)
		key := ed25519.NewKeyFromSeed(seed)
		before := bytes.Clone(key)
		raw, err := Encode(key)
		if err != nil || !bytes.Equal(key, before) {
			t.Fatal("encoding changed caller key", err)
		}
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		expected := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
		if !bytes.Equal(raw, expected) {
			t.Fatal("stdlib byte oracle differs")
		}
		// Independent fixed DER grammar: version 0, Ed25519 OID, nested seed OCTET STRING.
		prefix, _ := hex.DecodeString("302e020100300506032b657004220420")
		if !bytes.Equal(der, append(prefix, seed...)) {
			t.Fatal("fixed DER oracle differs")
		}
		input := bytes.Clone(raw)
		parsed, err := Parse(raw)
		if err != nil || !bytes.Equal(parsed, key) || !bytes.Equal(raw, input) {
			t.Fatal("parser changed key or input", err)
		}
		clear(raw)
		if !bytes.Equal(parsed, key) {
			t.Fatal("returned key aliases input")
		}
		raw, err = Encode(key)
		if err != nil {
			t.Fatal(err)
		}
		clear(key)
		if !bytes.Equal(raw, input) || !bytes.Equal(parsed, before) {
			t.Fatal("encoding or parsed key aliases caller key")
		}
		clear(parsed)
		clear(raw)
		clear(input)
		clear(before)
		clear(seed)
		clear(der)
		clear(expected)
	}
}

func TestEncodeRetainsSeedOnlyRepresentation(t *testing.T) {
	// The existing encoder admits any 64-byte input and encodes its seed. Purpose
	// and cached-public-half consistency are checked by the provisioning owner.
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))
	expected, err := Encode(key)
	if err != nil {
		t.Fatal(err)
	}
	key[len(key)-1] ^= 1
	actual, err := Encode(key)
	if err != nil || !bytes.Equal(actual, expected) {
		t.Fatal("encoder acceptance tightened", err)
	}
	clear(key)
	clear(actual)
	clear(expected)
	for _, n := range []int{0, 1, 31, 32, 63, 65, 128} {
		key := ed25519.PrivateKey(bytes.Repeat([]byte{1}, n))
		before := bytes.Clone(key)
		raw, err := Encode(key)
		if raw != nil || err != ErrInvalid || !errors.Is(err, ErrInvalid) || !bytes.Equal(key, before) {
			t.Fatalf("length %d: result/error/ownership", n)
		}
		clear(key)
		clear(before)
	}
}

func TestParseRefusesNoncanonicalPKCS8(t *testing.T) {
	seed := bytes.Repeat([]byte{9}, ed25519.SeedSize)
	defer clear(seed)
	key := ed25519.NewKeyFromSeed(seed)
	defer clear(key)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(der)
	raw := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	defer clear(raw)
	type privateInfo struct {
		Version    int
		Algorithm  pkix.AlgorithmIdentifier
		PrivateKey []byte
	}
	inner, err := asn1.Marshal(seed)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(inner)
	oid := asn1.ObjectIdentifier{1, 3, 101, 112}
	cases := map[string][]byte{
		"empty": nil, "garbage": []byte("not a key"),
		"prefix": append([]byte("prefix"), raw...), "suffix": append(bytes.Clone(raw), '\n'),
		"second block":  append(bytes.Clone(raw), raw...),
		"CRLF":          bytes.ReplaceAll(raw, []byte("\n"), []byte("\r\n")),
		"label":         pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}),
		"headers":       pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Headers: map[string]string{"X-Test": "value"}, Bytes: der}),
		"DER remainder": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: append(bytes.Clone(der), 0)}),
		"malformed DER": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte{0x30, 1}}),
	}
	for name, info := range map[string]privateInfo{
		"version":         {1, pkix.AlgorithmIdentifier{Algorithm: oid}, inner},
		"algorithm":       {0, pkix.AlgorithmIdentifier{Algorithm: asn1.ObjectIdentifier{1, 3, 101, 110}}, inner},
		"parameters":      {0, pkix.AlgorithmIdentifier{Algorithm: oid, Parameters: asn1.NullRawValue}, inner},
		"inner remainder": {0, pkix.AlgorithmIdentifier{Algorithm: oid}, append(bytes.Clone(inner), 0)},
		"short seed":      {0, pkix.AlgorithmIdentifier{Algorithm: oid}, []byte{4, 1, 9}},
		"long seed":       {0, pkix.AlgorithmIdentifier{Algorithm: oid}, append([]byte{4, 33}, bytes.Repeat([]byte{9}, 33)...)},
		"malformed seed":  {0, pkix.AlgorithmIdentifier{Algorithm: oid}, []byte{4, 32, 9}},
	} {
		encoded, e := asn1.Marshal(info)
		if e != nil {
			t.Fatal(e)
		}
		cases[name] = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded})
		clear(encoded)
	}
	for name, bad := range cases {
		t.Run(name, func(t *testing.T) {
			before := bytes.Clone(bad)
			defer clear(before)
			defer clear(bad)
			parsed, err := Parse(bad)
			defer clear(parsed)
			if parsed != nil || err != ErrInvalid || !errors.Is(err, ErrInvalid) || err.Error() != "original source preparation input unavailable" || errors.Unwrap(err) != nil {
				t.Fatal("refusal changed", err)
			}
			if !bytes.Equal(bad, before) {
				t.Fatal("parser erased caller input")
			}
		})
	}
	// All proper prefixes must fail without producing a partially owned key.
	for i := 0; i < len(raw); i++ {
		parsed, err := Parse(raw[:i])
		if parsed != nil || err != ErrInvalid {
			clear(parsed)
			t.Fatalf("accepted prefix %d", i)
		}
	}
	if strings.Contains(ErrInvalid.Error(), hex.EncodeToString(seed)) {
		t.Fatal("error contains key material")
	}
}
