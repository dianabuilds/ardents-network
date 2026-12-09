package strictjson

import "testing"

func TestDecodeObjectValidatesExactJSON(t *testing.T) {
	var declaration struct {
		Keys [2]string `json:"keys"`
	}
	if err := DecodeObject([]byte(`{"keys":["a","b"]}`), &declaration); err != nil || declaration.Keys != [2]string{"a", "b"} {
		t.Fatalf("valid declaration: %#v, %v", declaration, err)
	}
	for _, input := range []string{
		`{"Keys":["a","b"]}`,
		`{"keys":["a","b"],"keys":["a","b"]}`,
		`{"keys":["a","b","c"]}`,
		`{"keys":["a"]}`,
		`{"keys":["a",null]}`,
		`{"keys":["a","b"]} {}`,
	} {
		if err := DecodeObject([]byte(input), &declaration); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
}
