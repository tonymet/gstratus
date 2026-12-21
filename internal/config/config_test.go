package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrecedenceAndSet(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "active_config"), []byte("work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "properties"), []byte("[core]\nproject = legacy-proj\naccount = legacy@example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgDir := filepath.Join(dir, "configurations")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config_work"), []byte("[core]\nproject = cfg-proj\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := Load(dir, "")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if s.ActiveConfig != "work" {
		t.Fatalf("expected active_config work, got %q", s.ActiveConfig)
	}
	// Active config overrides properties; properties still supplies unset keys.
	if got := s.Resolve("core", "project", ""); got != "cfg-proj" {
		t.Fatalf("expected cfg-proj, got %q", got)
	}
	if got := s.Resolve("core", "account", ""); got != "legacy@example.com" {
		t.Fatalf("expected legacy@example.com, got %q", got)
	}
	// Default fallback.
	if got := s.Resolve("core", "verbosity", ""); got != "warning" {
		t.Fatalf("expected default warning, got %q", got)
	}
	// Env overrides active config.
	t.Setenv("CLOUDSDK_CORE_PROJECT", "env-proj")
	if got := s.Resolve("core", "project", ""); got != "env-proj" {
		t.Fatalf("expected env-proj, got %q", got)
	}
	// Flag overrides env.
	if got := s.Resolve("core", "project", "flag-proj"); got != "flag-proj" {
		t.Fatalf("expected flag-proj, got %q", got)
	}

	// Set persists to config_work.
	if err := s.Set("billing", "quota_project", "quota-123"); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	s2, err := Load(dir, "")
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if got := s2.Resolve("billing", "quota_project", ""); got != "quota-123" {
		t.Fatalf("expected quota-123 after reload, got %q", got)
	}
}
