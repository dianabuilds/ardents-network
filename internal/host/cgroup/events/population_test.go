package events

import (
	"strings"
	"testing"
)

func TestCgroupPopulationRequiresOneUnambiguousFlag(t *testing.T) {
	for _, test := range []struct {
		body      string
		populated bool
		valid     bool
	}{
		{"populated 0\nfrozen 0\n", false, true},
		{"frozen 1\npopulated 1\n", true, true},
		{"", false, false},
		{"populated 0\n", false, true},
		{"populated 1\n", true, true},
		{"frozen 0\n", false, false},
		{"unrelated 4\npopulated 0\n", false, true},
		{"populated 0\npopulated 1\n", false, false},
		{"populated 0 1\n", false, false},
		{"populated 0\npopulated 0\n", false, false},
		{"populated 0\nfrozen 0\nother 0\n", false, true},
		{"populated 2\nfrozen 0\n", false, false},
		{"populated 0\nfrozen 2\n", false, true},
		{strings.Repeat(" ", 1025), false, false},
	} {
		populated, err := parsePopulation([]byte(test.body))
		if (err == nil) != test.valid || populated != test.populated {
			t.Fatalf("%q: populated=%v error=%v", test.body, populated, err)
		}
	}
}

func TestPopulationIsIndependentOfFreezerState(t *testing.T) {
	for _, tc := range []struct {
		body      string
		populated bool
	}{
		{"populated 1\nfrozen 0\n", true},
		{"populated 0\nfrozen 1\n", false},
	} {
		got, err := parsePopulation([]byte(tc.body))
		if err != nil || got != tc.populated {
			t.Fatalf("independent kernel facts: %q got=%v want=%v err=%v", tc.body, got, tc.populated, err)
		}
	}
}
