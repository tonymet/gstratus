package output

import (
	"bytes"
	"strings"
	"testing"
)

func TestFormatsAndFilter(t *testing.T) {
	items := []map[string]any{
		{"name": "projects/p/secrets/alpha", "labels": map[string]any{"env": "prod"}, "createTime": "2026-01-01T00:00:00Z"},
		{"name": "projects/p/secrets/beta", "labels": map[string]any{"env": "dev"}, "createTime": "2026-01-02T00:00:00Z"},
	}

	// value(...) + filter
	var buf bytes.Buffer
	if err := Write(&buf, items, "value(name,labels.env)", "labels.env=prod AND name=projects/*/secrets/alp*", "table", nil); err != nil {
		t.Fatalf("Write value failed: %v", err)
	}
	if got := strings.TrimSpace(buf.String()); got != "projects/p/secrets/alpha\tprod" {
		t.Fatalf("unexpected value output: %q", got)
	}

	// csv
	buf.Reset()
	if err := Write(&buf, items, "csv(name,labels.env)", "", "table", nil); err != nil {
		t.Fatalf("Write csv failed: %v", err)
	}
	wantCSV := "name,labels.env\nprojects/p/secrets/alpha,prod\nprojects/p/secrets/beta,dev\n"
	if buf.String() != wantCSV {
		t.Fatalf("csv mismatch:\ngot:\n%s\nwant:\n%s", buf.String(), wantCSV)
	}

	// yaml
	buf.Reset()
	if err := Write(&buf, items[0], "yaml", "", "json", nil); err != nil {
		t.Fatalf("Write yaml failed: %v", err)
	}
	if !strings.Contains(buf.String(), "name: projects/p/secrets/alpha") || !strings.Contains(buf.String(), "  env: prod") {
		t.Fatalf("unexpected yaml output:\n%s", buf.String())
	}

	// table
	buf.Reset()
	if err := Write(&buf, items, "table(name,labels.env)", "", "json", nil); err != nil {
		t.Fatalf("Write table failed: %v", err)
	}
	if !strings.Contains(buf.String(), "NAME") || !strings.Contains(buf.String(), "LABELS_ENV") {
		t.Fatalf("unexpected table output:\n%s", buf.String())
	}
}
