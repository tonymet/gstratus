package specembed

import (
	"bytes"
	"embed"
	"fmt"
	"os"

	"github.com/tonymet/gstratus/internal/spec"
)

//go:embed gstratus.specs
var embeddedSpecs embed.FS

// OpenDefault opens GSTRATUS_SPEC_ARCHIVE if set, otherwise the embedded gstratus.specs.
func OpenDefault() (*spec.Archive, func() error, error) {
	if path := os.Getenv("GSTRATUS_SPEC_ARCHIVE"); path != "" {
		f, err := os.Open(path)
		if err != nil {
			return nil, nil, err
		}
		a, err := spec.OpenArchive(f)
		if err != nil {
			_ = f.Close()
			return nil, nil, err
		}
		return a, f.Close, nil
	}
	data, err := embeddedSpecs.ReadFile("gstratus.specs")
	if err != nil {
		return nil, nil, fmt.Errorf("read embedded specs: %w", err)
	}
	a, err := spec.OpenArchive(bytes.NewReader(data))
	if err != nil {
		return nil, nil, err
	}
	return a, func() error { return nil }, nil
}
