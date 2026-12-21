package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/tonymet/gstratus/internal/spec"
)

type Manifest struct {
	Services []ServiceEntry `json:"services"`
}

type ServiceEntry struct {
	Service      string   `json:"service"`
	Version      string   `json:"version"`
	DiscoveryURL string   `json:"discoveryUrl"`
	Methods      []string `json:"methods"`
}

type rawDiscovery struct {
	Kind             string                 `json:"kind"`
	DiscoveryVersion string                 `json:"discoveryVersion"`
	ID               string                 `json:"id"`
	Name             string                 `json:"name"`
	Version          string                 `json:"version"`
	BaseURL          string                 `json:"baseUrl"`
	Resources        map[string]rawResource `json:"resources"`
}

type rawResource struct {
	Methods   map[string]rawMethod   `json:"methods,omitempty"`
	Resources map[string]rawResource `json:"resources,omitempty"`
}

type rawMethod struct {
	ID         string              `json:"id"`
	Path       string              `json:"path"`
	HTTPMethod string              `json:"httpMethod"`
	Parameters map[string]rawParam `json:"parameters,omitempty"`
	Scopes     []string            `json:"scopes,omitempty"`
}

type rawParam struct {
	Type     string `json:"type"`
	Location string `json:"location"`
	Required bool   `json:"required,omitempty"`
}

func main() {
	manifestPath := flag.String("manifest", "specs/manifest.json", "path to target manifest JSON")
	outDir := flag.String("out", "specs", "output directory for *.pruned.json")
	rawDir := flag.String("raw-dir", "", "optional local directory with <service>.<version>.json instead of HTTP fetch")
	scaffoldCLI := flag.Bool("scaffold-cli", false, "scaffold missing <service>.cli.json files")
	flag.Parse()

	b, err := os.ReadFile(*manifestPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "specsync: read manifest: %v\n", err)
		os.Exit(1)
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		fmt.Fprintf(os.Stderr, "specsync: parse manifest: %v\n", err)
		os.Exit(1)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	for _, svc := range m.Services {
		rawBytes, err := loadDiscovery(client, svc, *rawDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "specsync: %s:%s: %v\n", svc.Service, svc.Version, err)
			os.Exit(1)
		}
		pruned, foundMethods, err := pruneDiscovery(rawBytes, svc.Methods)
		if err != nil {
			fmt.Fprintf(os.Stderr, "specsync: prune %s:%s: %v\n", svc.Service, svc.Version, err)
			os.Exit(1)
		}
		outBytes, err := json.MarshalIndent(pruned, "", "  ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "specsync: marshal %s:%s: %v\n", svc.Service, svc.Version, err)
			os.Exit(1)
		}
		outBytes = append(outBytes, '\n')
		outPath := filepath.Join(*outDir, fmt.Sprintf("%s.%s.pruned.json", svc.Service, svc.Version))
		if err := os.WriteFile(outPath, outBytes, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "specsync: write %s: %v\n", outPath, err)
			os.Exit(1)
		}
		fmt.Printf("specsync: wrote %s (%d methods)\n", outPath, len(foundMethods))

		if *scaffoldCLI {
			cliPath := filepath.Join(*outDir, svc.Service+".cli.json")
			if _, err := os.Stat(cliPath); os.IsNotExist(err) {
				clis := scaffoldCLISpecs(svc.Service, foundMethods)
				cb, _ := json.MarshalIndent(clis, "", "  ")
				cb = append(cb, '\n')
				if err := os.WriteFile(cliPath, cb, 0o644); err != nil {
					fmt.Fprintf(os.Stderr, "specsync: write %s: %v\n", cliPath, err)
					os.Exit(1)
				}
				fmt.Printf("specsync: scaffolded %s (%d commands)\n", cliPath, len(clis))
			}
		}
	}
}

func loadDiscovery(client *http.Client, svc ServiceEntry, rawDir string) ([]byte, error) {
	if rawDir != "" {
		return os.ReadFile(filepath.Join(rawDir, fmt.Sprintf("%s.%s.json", svc.Service, svc.Version)))
	}
	u := svc.DiscoveryURL
	if u == "" {
		u = fmt.Sprintf("https://%s.googleapis.com/$discovery/rest?version=%s", svc.Service, svc.Version)
	}
	resp, err := client.Get(u)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, u)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 32<<20))
}

func pruneDiscovery(rawBytes []byte, allowlist []string) (*rawDiscovery, []rawMethod, error) {
	var doc rawDiscovery
	if err := json.Unmarshal(rawBytes, &doc); err != nil {
		return nil, nil, err
	}
	allowed := make(map[string]bool, len(allowlist))
	for _, id := range allowlist {
		allowed[id] = true
	}

	var found []rawMethod
	prunedRes := pruneResourceMap(doc.Resources, allowed, &found)
	doc.Resources = prunedRes
	sort.Slice(found, func(i, j int) bool { return found[i].ID < found[j].ID })
	return &doc, found, nil
}

func pruneResourceMap(in map[string]rawResource, allowed map[string]bool, found *[]rawMethod) map[string]rawResource {
	out := make(map[string]rawResource)
	for rName, res := range in {
		prunedMethods := make(map[string]rawMethod)
		for mName, m := range res.Methods {
			if !allowed[m.ID] {
				continue
			}
			// Keep only minimal parameter fields.
			params := make(map[string]rawParam, len(m.Parameters))
			for pName, p := range m.Parameters {
				if p.Location == "path" || p.Location == "query" {
					params[pName] = rawParam{Type: p.Type, Location: p.Location, Required: p.Required}
				}
			}
			pm := rawMethod{
				ID:         m.ID,
				Path:       m.Path,
				HTTPMethod: m.HTTPMethod,
				Parameters: params,
				Scopes:     m.Scopes,
			}
			prunedMethods[mName] = pm
			*found = append(*found, pm)
		}
		subRes := pruneResourceMap(res.Resources, allowed, found)
		if len(prunedMethods) > 0 || len(subRes) > 0 {
			out[rName] = rawResource{
				Methods:   prunedMethods,
				Resources: subRes,
			}
		}
	}
	return out
}

func scaffoldCLISpecs(service string, methods []rawMethod) []spec.CLISpec {
	var out []spec.CLISpec
	for _, m := range methods {
		parts := strings.Split(m.ID, ".")
		if len(parts) < 2 {
			continue
		}
		action := parts[len(parts)-1]
		resource := strings.Join(parts[1:len(parts)-1], " ")
		cliAction := action
		respKey := ""
		switch action {
		case "get":
			cliAction = "describe"
		case "aggregatedList":
			cliAction = "list"
			respKey = "aggregated:" + parts[len(parts)-2]
		case "list":
			respKey = "items"
		}
		cmd := strings.TrimSpace(fmt.Sprintf("%s %s %s", service, resource, cliAction))
		out = append(out, spec.CLISpec{
			Command:     cmd,
			Summary:     fmt.Sprintf("%s %s.", strings.ToUpper(cliAction[:1])+cliAction[1:], resource),
			Usage:       "gstratus " + cmd,
			APIMethodID: m.ID,
			ResponseKey: respKey,
		})
	}
	return out
}
