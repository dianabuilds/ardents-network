package endpoint

import "testing"

func TestBoundDeclarationsUsePortablePathsAndRequireBothSources(t *testing.T) {
	headless := []byte(`{"schema":"ardents-headless-runtime-v2","role":"reader","application_socket":"/run/ardents/application.sock"}`)
	complete := []byte(`{"schema":"ardents-source-plan-v1","sources":[{"address":"127.0.0.1:9401"},{"address":"127.0.0.1:9402"}]}`)
	plan, sources, err := Declarations(headless, complete)
	if err != nil || plan.ApplicationSocket != "/run/ardents/application.sock" || len(sources.Sources) != 2 {
		t.Fatalf("bound declarations: plan=%+v sources=%+v err=%v", plan, sources, err)
	}
	incomplete := []byte(`{"schema":"ardents-source-plan-v1","sources":[{"address":"127.0.0.1:9401"}]}`)
	if _, _, err := Declarations(headless, incomplete); err == nil {
		t.Fatal("accepted a single Source")
	}
}

func TestBoundDeclarationsRefuseSplitPermissionParents(t *testing.T) {
	source := []byte(`{"schema":"ardents-source-plan-v1","sources":[{},{}]}`)
	for _, raw := range []string{
		`{"schema":"ardents-headless-runtime-v2","role":"reader","reader_permission":{"request_path":"/one/request","response_path":"/two/response"}}`,
		`{"schema":"ardents-headless-runtime-v2","reader_permission":{"request_path":"/one/request","response_path":"/one/response"},"publisher_permission":{"request_path":"/one/request2","response_path":"/two/response2"}}`,
	} {
		if _, _, err := Declarations([]byte(raw), source); err == nil {
			t.Fatal("bound declaration accepted split permission parents")
		}
	}
}
