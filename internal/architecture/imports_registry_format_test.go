package architecture

import "testing"

func TestExternalTestRegistryRejectsAmbiguousScopes(t *testing.T) {
	const heading = "\n## External test self imports\n\n| Package | Allowed test files |\n| --- | --- |\n"
	for _, tc := range []struct{ name, rows string }{
		{"missing section", ""},
		{"empty table", heading},
		{"malformed row", heading + "| internal/domain/example |\n"},
		{"missing owner", heading + "| | all tests |\n"},
		{"duplicate owner", heading + "| internal/domain/example | all tests |\n| internal/domain/example | `a_test.go` |\n"},
		{"nested file", heading + "| internal/domain/example | `nested/a_test.go` |\n"},
		{"production file", heading + "| internal/domain/example | `a.go` |\n"},
		{"duplicate file", heading + "| internal/domain/example | `a_test.go`, `a_test.go` |\n"},
		{"mixed scope", heading + "| internal/domain/example | all tests, `a_test.go` |\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseSelfTestImports(tc.rows); err == nil {
				t.Fatal("ambiguous or invalid registry accepted")
			}
		})
	}
	parsed, err := parseSelfTestImports(heading + "| internal/domain/example | all tests |\n| tests/example | `a_test.go`, `b_test.go` |\n\n## Next section\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed) != 2 || !parsed["internal/domain/example"]["all tests"] || !parsed["tests/example"]["a_test.go"] || !parsed["tests/example"]["b_test.go"] {
		t.Fatalf("lost exact scopes: %#v", parsed)
	}
}
