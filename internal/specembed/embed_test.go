package specembed

import (
	"errors"
	"testing"

	"github.com/tonymet/gstratus/internal/spec"
)

func TestOpenDefaultEmbedded(t *testing.T) {
	a, closeFn, err := OpenDefault()
	if err != nil {
		t.Fatalf("OpenDefault failed: %v", err)
	}
	defer func() { _ = closeFn() }()

	cliSpec, err := a.GetCLI("secrets versions access")
	if err != nil {
		t.Fatalf("GetCLI failed: %v", err)
	}
	if cliSpec.APIMethodID != "secretmanager.projects.secrets.versions.access" {
		t.Fatalf("unexpected APIMethodID: %s", cliSpec.APIMethodID)
	}

	apiSpec, err := a.GetAPI("secretmanager.projects.secrets.create")
	if err != nil {
		t.Fatalf("GetAPI failed: %v", err)
	}
	if apiSpec.HTTPMethod != "POST" || apiSpec.Path != "v1/{+parent}/secrets" {
		t.Fatalf("unexpected APISpec: %+v", apiSpec)
	}

	if _, err := a.GetCLI("nonexistent command"); !errors.Is(err, spec.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}
