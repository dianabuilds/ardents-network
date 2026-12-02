package endpoint

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestDualInstallationRequestBindsBothRoles(t *testing.T) {
	base := filepath.Join(t.TempDir(), "participant")
	input := InstallationRequest(t, filepath.Join(base, "bundle"), strings.Repeat("ab", 32), filepath.Join(base, "floors"))
	var report struct {
		Headless struct {
			Role   json.RawMessage `json:"role"`
			Reader struct {
				Maxima [3]int `json:"maxima"`
			} `json:"reader_permission"`
			Publisher struct {
				Request  string `json:"request_path"`
				Response string `json:"response_path"`
				Maxima   [3]int `json:"maxima"`
			} `json:"publisher_permission"`
			AdministrationSocket string `json:"administration_socket"`
			InstanceRoot         string `json:"service_instance_root"`
		} `json:"headless"`
	}
	for _, profile := range []struct {
		name              string
		largeTransfer     bool
		reader, publisher [3]int
	}{
		{"ordinary", false, [3]int{32, 32, 0}, [3]int{32, 32, 8}},
		{"large transfer", true, [3]int{128, 96, 0}, [3]int{96, 96, 8}},
	} {
		t.Run(profile.name, func(t *testing.T) {
			if err := json.Unmarshal([]byte(DualInstallationRequest(t, string(input), base, profile.largeTransfer)), &report); err != nil {
				t.Fatal(err)
			}
			got := report.Headless
			if got.Role != nil || got.Reader.Maxima != profile.reader || got.Publisher.Maxima != profile.publisher ||
				got.Publisher.Request != filepath.Join(base, "publisher-permission", "request") ||
				got.Publisher.Response != filepath.Join(base, "publisher-permission", "response") ||
				got.AdministrationSocket != filepath.Join(base, "administration", "socket") ||
				got.InstanceRoot != filepath.Join(base, "instance") {
				t.Fatalf("unexpected dual-role fixture: %+v", got)
			}
		})
	}
}
