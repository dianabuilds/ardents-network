package strictjson

import (
	"errors"
	"reflect"
	"testing"
)

func TestDecodeDeclarationRequiredFields(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		fields    []string
		want      map[string]any
		valid     bool
	}{
		{"empty", `{}`, nil, map[string]any{}, true},
		{"ordinary", ` {"a":1,"b":"x"} `, []string{"a", "b"}, map[string]any{"a": float64(1), "b": "x"}, true},
		{"repeated requirement", `{"a":1}`, []string{"a", "a"}, map[string]any{"a": float64(1)}, true},
		{"escaped name", `{"\u0061":1}`, []string{"a"}, map[string]any{"a": float64(1)}, true},
		{"nested ordinary decoding", `{"a":{"x":null,"x":2,"other":null}}`, []string{"a"}, map[string]any{"a": map[string]any{"x": float64(2), "other": nil}}, true},
		{"array null", `{"a":[null]}`, []string{"a"}, map[string]any{"a": []any{nil}}, true},
		{"no input", ``, nil, nil, false},
		{"array root", `[]`, nil, nil, false},
		{"null root", `null`, nil, nil, false},
		{"missing", `{}`, []string{"a"}, nil, false},
		{"unknown", `{"a":1,"b":2}`, []string{"a"}, nil, false},
		{"case", `{"A":1}`, []string{"a"}, nil, false},
		{"null", `{"a": null }`, []string{"a"}, nil, false},
		{"duplicate", `{"a":1,"a":2}`, []string{"a"}, nil, false},
		{"escaped duplicate", `{"a":1,"\u0061":2}`, []string{"a"}, nil, false},
		{"truncated", `{"a":`, []string{"a"}, nil, false},
		{"malformed nested", `{"a":[1,]}`, []string{"a"}, nil, false},
		{"trailing object", `{"a":1}{}`, []string{"a"}, nil, false},
		{"trailing token", `{"a":1}x`, []string{"a"}, nil, false},
		{"trailing null", `{"a":1}null`, []string{"a"}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got map[string]any
			err := DecodeDeclaration([]byte(tc.raw), &got, tc.fields...)
			if tc.valid {
				if err != nil {
					t.Fatal(err)
				}
			} else if err != ErrDeclaration || !errors.Is(err, ErrDeclaration) || err.Error() != "original source preparation input unavailable" || errors.Unwrap(err) != nil {
				t.Fatalf("error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v want %#v", got, tc.want)
			}
		})
	}
}

func TestDecodeDeclarationTypedDecoding(t *testing.T) {
	type nested struct {
		X int `json:"x"`
	}
	type declaration struct {
		A int    `json:"a"`
		B [2]int `json:"b"`
		C nested `json:"c"`
	}
	for _, tc := range []struct {
		name, raw string
		want      declaration
		valid     bool
	}{
		{"short array and unknown nested field", `{"a":1,"b":[2],"c":{"x":3,"ignored":4}}`, declaration{1, [2]int{2, 0}, nested{3}}, true},
		{"long array and duplicate nested field", `{"a":1,"b":[2,3,4],"c":{"x":5,"x":6}}`, declaration{1, [2]int{2, 3}, nested{6}}, true},
		{"typed error retains partial result", `{"a":1,"b":"bad","c":{"x":3}}`, declaration{1, [2]int{8, 9}, nested{3}}, false},
		{"structural error leaves destination", `{"a":1,"b":[2]}`, declaration{7, [2]int{8, 9}, nested{10}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := declaration{7, [2]int{8, 9}, nested{10}}
			err := DecodeDeclaration([]byte(tc.raw), &got, "a", "b", "c")
			if (err == nil) != tc.valid || err != nil && err != ErrDeclaration {
				t.Fatalf("error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %#v want %#v", got, tc.want)
			}
		})
	}
	var nilPointer *declaration
	for _, value := range []any{nil, nilPointer, declaration{}} {
		if err := DecodeDeclaration([]byte(`{}`), value); err != ErrDeclaration {
			t.Fatalf("invalid destination %T: %v", value, err)
		}
	}
}

type declarationRecorder struct {
	calls   int
	raw     string
	failure error
}

func (v *declarationRecorder) UnmarshalJSON(raw []byte) error {
	v.calls++
	v.raw = string(raw)
	return v.failure
}

func TestDecodeDeclarationCustomDecoder(t *testing.T) {
	cause := errors.New("private decoder detail")
	for _, tc := range []struct {
		name, raw string
		failure   error
		calls     int
		valid     bool
	}{
		{"valid", `{"a":1}`, nil, 1, true},
		{"custom failure", `{"a":1}`, cause, 1, false},
		{"before custom decoder", `{"a":null}`, nil, 0, false},
		{"duplicate before custom decoder", `{"a":1,"a":2}`, nil, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := declarationRecorder{failure: tc.failure}
			err := DecodeDeclaration([]byte(tc.raw), &got, "a")
			if (err == nil) != tc.valid || err != nil && err != ErrDeclaration || errors.Is(err, cause) {
				t.Fatalf("error: %v", err)
			}
			if got.calls != tc.calls || tc.calls != 0 && got.raw != tc.raw {
				t.Fatalf("decoder effects: %#v", got)
			}
		})
	}
}
