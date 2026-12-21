package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/tonymet/gstratus/internal/spec"
)

type discoveryDoc struct {
	Name      string                       `json:"name"`
	Version   string                       `json:"version"`
	BaseURL   string                       `json:"baseUrl"`
	Resources map[string]discoveryResource `json:"resources"`
}

type discoveryResource struct {
	Methods   map[string]discoveryMethod   `json:"methods"`
	Resources map[string]discoveryResource `json:"resources"`
}

type discoveryMethod struct {
	ID         string                    `json:"id"`
	Path       string                    `json:"path"`
	HTTPMethod string                    `json:"httpMethod"`
	Parameters map[string]discoveryParam `json:"parameters"`
	Scopes     []string                  `json:"scopes"`
}

type discoveryParam struct {
	Type     string `json:"type"`
	Location string `json:"location"`
	Required bool   `json:"required"`
}

func main() {
	specDir := flag.String("dir", "specs", "directory containing *.pruned.json and *.cli.json")
	outPath := flag.String("out", "internal/specembed/gstratus.specs", "output seekable spec archive")
	listOnly := flag.Bool("list", false, "list contents of the .specs archive at -out")
	flag.Parse()

	if *listOnly {
		if err := listArchive(*outPath); err != nil {
			fmt.Fprintf(os.Stderr, "specgen: list %s: %v\n", *outPath, err)
			os.Exit(1)
		}
		return
	}

	records := make(map[string][]byte)

	apiFiles, err := filepath.Glob(filepath.Join(*specDir, "*.pruned.json"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "specgen: glob pruned json: %v\n", err)
		os.Exit(1)
	}
	sort.Strings(apiFiles)
	for _, p := range apiFiles {
		raw, err := os.ReadFile(p)
		if err != nil {
			fmt.Fprintf(os.Stderr, "specgen: read %s: %v\n", p, err)
			os.Exit(1)
		}
		var doc discoveryDoc
		if err := json.Unmarshal(raw, &doc); err != nil {
			fmt.Fprintf(os.Stderr, "specgen: parse json %s: %v\n", p, err)
			os.Exit(1)
		}
		if err := collectMethods(doc, doc.Resources, records); err != nil {
			fmt.Fprintf(os.Stderr, "specgen: collect methods from %s: %v\n", p, err)
			os.Exit(1)
		}
	}

	cliFiles, err := filepath.Glob(filepath.Join(*specDir, "*.cli.json"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "specgen: glob cli json: %v\n", err)
		os.Exit(1)
	}
	sort.Strings(cliFiles)
	for _, p := range cliFiles {
		raw, err := os.ReadFile(p)
		if err != nil {
			fmt.Fprintf(os.Stderr, "specgen: read %s: %v\n", p, err)
			os.Exit(1)
		}
		var cmds []spec.CLISpec
		if err := json.Unmarshal(raw, &cmds); err != nil {
			fmt.Fprintf(os.Stderr, "specgen: parse cli json %s: %v\n", p, err)
			os.Exit(1)
		}
		for _, c := range cmds {
			if c.Command == "" {
				continue
			}
			records[c.Command+".cli.bin"] = spec.EncodeCLISpec(c)
		}
	}

	f, err := os.Create(*outPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "specgen: create %s: %v\n", *outPath, err)
		os.Exit(1)
	}
	if err := spec.WriteArchive(f, records); err != nil {
		_ = f.Close()
		fmt.Fprintf(os.Stderr, "specgen: write archive: %v\n", err)
		os.Exit(1)
	}
	if err := f.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "specgen: close %s: %v\n", *outPath, err)
		os.Exit(1)
	}
	fmt.Printf("specgen: wrote %d records (%d api files, %d cli files) to %s\n", len(records), len(apiFiles), len(cliFiles), *outPath)
}

func collectMethods(doc discoveryDoc, res map[string]discoveryResource, records map[string][]byte) error {
	for _, r := range res {
		for _, m := range r.Methods {
			params := make(map[string]spec.ParamSpec, len(m.Parameters))
			for pName, pm := range m.Parameters {
				params[pName] = spec.ParamSpec{
					Name:     pName,
					Location: pm.Location,
					Type:     pm.Type,
					Required: pm.Required,
				}
			}
			records[m.ID+".api.bin"] = spec.EncodeAPISpec(spec.APISpec{
				ID:         m.ID,
				Service:    doc.Name,
				Version:    doc.Version,
				BaseURL:    doc.BaseURL,
				HTTPMethod: m.HTTPMethod,
				Path:       m.Path,
				Parameters: params,
				Scopes:     m.Scopes,
			})
		}
		if err := collectMethods(doc, r.Resources, records); err != nil {
			return err
		}
	}
	return nil
}

func listArchive(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	a, err := spec.OpenArchive(f)
	if err != nil {
		return err
	}
	entries := a.Entries()
	fmt.Printf("%-52s %10s %8s\n", "KEY", "OFFSET", "BYTES")
	for _, e := range entries {
		fmt.Printf("%-52s %10d %8d\n", e.Key, e.Offset, e.Length)
	}
	return nil
}
