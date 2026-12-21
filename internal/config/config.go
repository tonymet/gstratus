package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Store manages ~/.config/gcloud configuration files and precedence resolution.
type Store struct {
	Dir          string
	ActiveConfig string
	// Sections holds parsed INI data: section -> key -> value.
	Sections map[string]map[string]string
}

var defaults = map[string]map[string]string{
	"core": {
		"verbosity": "warning",
	},
}

// ResolveDir returns CLOUDSDK_CONFIG or ~/.config/gcloud.
func ResolveDir() (string, error) {
	if d := os.Getenv("CLOUDSDK_CONFIG"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "gcloud"), nil
}

// Load reads active_config, properties, and configurations/config_<name>.
// Missing files are treated as empty configuration rather than errors.
func Load(dir string, configOverride string) (*Store, error) {
	if dir == "" {
		var err error
		dir, err = ResolveDir()
		if err != nil {
			return nil, err
		}
	}

	active := configOverride
	if active == "" {
		active = os.Getenv("CLOUDSDK_ACTIVE_CONFIG_NAME")
	}
	if active == "" {
		if b, err := os.ReadFile(filepath.Join(dir, "active_config")); err == nil {
			active = strings.TrimSpace(string(b))
		}
	}
	if active == "" {
		active = "default"
	}

	sections := make(map[string]map[string]string)
	// Base legacy properties file (lowest file precedence).
	if err := parseINIFile(filepath.Join(dir, "properties"), sections); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	// Active named configuration overrides properties.
	cfgPath := filepath.Join(dir, "configurations", "config_"+active)
	if err := parseINIFile(cfgPath, sections); err != nil && !os.IsNotExist(err) {
		return nil, err
	}

	return &Store{
		Dir:          dir,
		ActiveConfig: active,
		Sections:     sections,
	}, nil
}

// ParseProperty splits "section/key" or bare "key" (defaults to "core" section).
func ParseProperty(prop string) (section, key string) {
	if idx := strings.IndexByte(prop, '/'); idx >= 0 {
		return strings.TrimSpace(prop[:idx]), strings.TrimSpace(prop[idx+1:])
	}
	return "core", strings.TrimSpace(prop)
}

// Resolve applies strict precedence:
// CLI flag > CLOUDSDK_<SECTION>_<PROP> env var > active config > default.
func (s *Store) Resolve(section, key, flagVal string) string {
	if flagVal != "" {
		return flagVal
	}
	envKey := "CLOUDSDK_" + strings.ToUpper(strings.ReplaceAll(section, "-", "_")) + "_" + strings.ToUpper(strings.ReplaceAll(key, "-", "_"))
	if v := os.Getenv(envKey); v != "" {
		return v
	}
	if s != nil {
		if sec, ok := s.Sections[section]; ok {
			if v, ok := sec[key]; ok && v != "" {
				return v
			}
		}
	}
	if sec, ok := defaults[section]; ok {
		if v, ok := sec[key]; ok {
			return v
		}
	}
	return ""
}

// Set updates a property in configurations/config_<active> and persists it.
func (s *Store) Set(section, key, value string) error {
	if section == "" {
		section = "core"
	}
	if s.Sections == nil {
		s.Sections = make(map[string]map[string]string)
	}
	if s.Sections[section] == nil {
		s.Sections[section] = make(map[string]string)
	}
	s.Sections[section][key] = value

	cfgDir := filepath.Join(s.Dir, "configurations")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		return fmt.Errorf("create configurations dir: %w", err)
	}
	cfgPath := filepath.Join(cfgDir, "config_"+s.ActiveConfig)
	return writeINIFile(cfgPath, s.Sections)
}

func parseINIFile(path string, dst map[string]map[string]string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	currentSection := "core"
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			currentSection = strings.TrimSpace(line[1 : len(line)-1])
			if dst[currentSection] == nil {
				dst[currentSection] = make(map[string]string)
			}
			continue
		}
		if eq := strings.IndexByte(line, '='); eq > 0 {
			k := strings.TrimSpace(line[:eq])
			v := strings.TrimSpace(line[eq+1:])
			if dst[currentSection] == nil {
				dst[currentSection] = make(map[string]string)
			}
			dst[currentSection][k] = v
		}
	}
	return scanner.Err()
}

func writeINIFile(path string, sections map[string]map[string]string) error {
	secNames := make([]string, 0, len(sections))
	for sec := range sections {
		secNames = append(secNames, sec)
	}
	sort.Strings(secNames)

	var b strings.Builder
	for i, sec := range secNames {
		keys := make([]string, 0, len(sections[sec]))
		for k := range sections[sec] {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) == 0 {
			continue
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "[%s]\n", sec)
		for _, k := range keys {
			fmt.Fprintf(&b, "%s = %s\n", k, sections[sec][k])
		}
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}
