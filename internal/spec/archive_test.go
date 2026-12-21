package spec

import (
	"bytes"
	"errors"
	"testing"
)

func TestWriteAndOpenArchive(t *testing.T) {
	cli := CLISpec{
		Command:     "alpha",
		Summary:     "first",
		Usage:       "gstratus alpha ARG",
		APIMethodID: "svc.v1.alpha",
		Args:        []ArgSpec{{Name: "ARG", Description: "arg", Required: true}},
		Flags:       []FlagSpec{{Name: "dry-run", Type: "bool", Negatable: true}},
	}
	api := APISpec{
		ID:         "svc.v1.alpha",
		Service:    "svc",
		Version:    "v1",
		BaseURL:    "https://example.googleapis.com/",
		HTTPMethod: "POST",
		Path:       "v1/{+parent}/items",
		Parameters: map[string]ParamSpec{
			"parent": {Name: "parent", Location: "path", Type: "string", Required: true},
		},
		Scopes: []string{"https://www.googleapis.com/auth/cloud-platform"},
	}

	var buf bytes.Buffer
	if err := WriteArchive(&buf, map[string][]byte{
		"alpha.cli.bin":        EncodeCLISpec(cli),
		"svc.v1.alpha.api.bin": EncodeAPISpec(api),
	}); err != nil {
		t.Fatalf("WriteArchive failed: %v", err)
	}
	a, err := OpenArchive(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("OpenArchive failed: %v", err)
	}
	keys := a.Keys()
	if len(keys) != 2 || keys[0] != "alpha.cli.bin" || keys[1] != "svc.v1.alpha.api.bin" {
		t.Fatalf("unexpected keys: %v", keys)
	}
	gotCLI, err := a.GetCLI("alpha")
	if err != nil || gotCLI.Summary != "first" || len(gotCLI.Args) != 1 || len(gotCLI.Flags) != 1 || !gotCLI.Flags[0].Negatable {
		t.Fatalf("GetCLI failed: %v, %+v", err, gotCLI)
	}
	gotAPI, err := a.GetAPI("svc.v1.alpha")
	if err != nil || gotAPI.HTTPMethod != "POST" || !gotAPI.Parameters["parent"].Required || len(gotAPI.Scopes) != 1 {
		t.Fatalf("GetAPI failed: %v, %+v", err, gotAPI)
	}
	if _, err := a.GetCLI("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}
