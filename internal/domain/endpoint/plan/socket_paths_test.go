package plan

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestInstalledSocketPathLimits(t *testing.T) {
	for _, socket := range []struct {
		name           string
		dualRole       bool
		administration bool
	}{
		{name: "reader/application"},
		{name: "dual-role/application", dualRole: true},
		{name: "dual-role/administration", dualRole: true, administration: true},
	} {
		for _, mode := range []struct {
			name    string
			initial bool
		}{{"initial", true}, {"replacement", false}} {
			const parent = "/local/sockets"
			prefix := parent + "/"
			ascii := prefix + strings.Repeat("s", 107-len(prefix))
			utf8 := prefix + strings.Repeat("s", 105-len(prefix)) + "é"
			for _, boundary := range []struct {
				name     string
				path     string
				rejected bool
			}{
				{"ascii-107", ascii, false},
				{"ascii-108", ascii + "s", true},
				{"utf8-107", utf8, false},
				{"utf8-108", utf8 + "s", true},
			} {
				t.Run(socket.name+"/"+mode.name+"/"+boundary.name, func(t *testing.T) {
					request := socketPathDeclaration(t, socket.dualRole)
					if !mode.initial {
						request.ManifestSHA256 = ""
					}
					cause := "application socket path exceeds 107 bytes on Linux"
					if socket.administration {
						request.Headless.AdministrationSocket = boundary.path
						cause = "administration socket path exceeds 107 bytes on Linux"
					} else {
						request.Headless.ApplicationSocket = boundary.path
					}
					raw := encodeSocketPathDeclaration(t, request)
					document, err := Decode(t.Context(), raw, mode.initial)
					dirs, projectionErr := WritableDirectories(request)
					if boundary.rejected {
						_, checked := document.Declaration()
						if checked || !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), cause) {
							t.Fatalf("plan did not refuse %d bytes before yielding a declaration: %v", len(boundary.path), err)
						}
						if dirs != nil || projectionErr == nil || projectionErr.Error() != cause {
							t.Fatalf("direct projection = %v, %v", dirs, projectionErr)
						}
						return
					}
					if err != nil || projectionErr != nil {
						t.Fatalf("%d bytes: plan = %v, direct projection = %v", len(boundary.path), err, projectionErr)
					}
					checked, ok := document.Declaration()
					if !ok || checked.Headless.ApplicationSocket != request.Headless.ApplicationSocket ||
						checked.Headless.AdministrationSocket != request.Headless.AdministrationSocket {
						t.Fatal("checked plan did not preserve the socket declarations")
					}
					wantDirs := []string{"/entry", parent, "/permissions", "/roles", "/state", "/tokens"}
					if socket.dualRole {
						wantDirs = []string{"/entry", "/instance", parent, "/permissions", "/publication", "/roles", "/socket", "/state", "/tokens"}
					}
					if !slices.Equal(dirs, wantDirs) {
						t.Fatalf("writable projection = %v, want %v", dirs, wantDirs)
					}
				})
			}
		}
	}
}

func TestInstalledSocketPathPreservesOtherInputRules(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*Headless)
		cause  string
	}{
		{"reader-with-administration", func(h *Headless) {
			h.AdministrationSocket = "/socket/" + strings.Repeat("s", 100)
		}, "reader runtime cannot select Publisher inputs"},
		{"noncanonical", func(h *Headless) {
			h.ApplicationSocket = "/socket//" + strings.Repeat("s", 100)
		}, "endpoint runtime paths must be distinct, absolute and canonical"},
		{"nul", func(h *Headless) {
			h.ApplicationSocket = "/socket/\x00" + strings.Repeat("s", 100)
		}, "installation declaration path is invalid"},
		{"permission-parent", func(h *Headless) {
			h.ApplicationSocket = "/socket/" + strings.Repeat("s", 100)
			h.ReaderPermission.ResponsePath = "/elsewhere/response"
		}, "permission request and response must share a parent"},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := socketPathDeclaration(t, false)
			test.change(&request.Headless)
			_, err := Decode(t.Context(), encodeSocketPathDeclaration(t, request), true)
			if !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), test.cause) {
				t.Fatalf("want original %q refusal, got %v", test.cause, err)
			}
		})
	}

	request := socketPathDeclaration(t, false)
	long := strings.Repeat("x", 108)
	request.Headless.EntryStateRoot = "/entry-" + long
	request.Headless.ReaderPermission.RequestPath = "/permissions/" + long
	if _, err := DecodeDeclaration(encodeSocketPathDeclaration(t, request)); err != nil {
		t.Fatalf("socket limit affected a state root or Permission input: %v", err)
	}
	dirs, err := WritableDirectories(request)
	if err != nil || !slices.Contains(dirs, request.Headless.EntryStateRoot) || !slices.Contains(dirs, "/permissions") {
		t.Fatalf("state and Permission writable projection = %v, %v", dirs, err)
	}
}

func socketPathDeclaration(t *testing.T, dualRole bool) Declaration {
	t.Helper()
	var request Declaration
	if err := json.Unmarshal(requestFixture(), &request); err != nil {
		t.Fatal(err)
	}
	if dualRole {
		request.Headless.Role = ""
		request.Headless.AdministrationSocket = "/socket/administration"
		request.Headless.AdministrationPrincipal = strings.Repeat("09", 32)
		request.Headless.PublicationRoot = "/publication"
		request.Headless.ServiceInstanceRoot = "/instance"
		request.Headless.PublisherPermission = Permission{
			RequestPath: "/permissions/publisher-request", ResponsePath: "/permissions/publisher-response",
			Maxima: [3]uint32{128},
		}
	}
	return request
}

func encodeSocketPathDeclaration(t *testing.T, request Declaration) []byte {
	t.Helper()
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return append(raw, '\n')
}
