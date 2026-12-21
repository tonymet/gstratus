package exec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"

	"github.com/tonymet/gstratus/internal/output"
	"github.com/tonymet/gstratus/internal/spec"
	"github.com/tonymet/gstratus/internal/transport"
)

// Options configures generic spec-driven REST execution.
type Options struct {
	BaseURLOverride string
	Project         string
	DefaultZone     string
	DefaultRegion   string
	Format          string
	Filter          string
	Client          *transport.Client
	Stdout          io.Writer
	Stderr          io.Writer
}

// ExecuteSpec resolves a CLI command and API method from archive, binds args/flags
// to path/query parameters, handles pagination, and formats output.
// Returns (exitCode, true) if the command exists in archive, or (0, false) if not found.
func ExecuteSpec(ctx context.Context, archive *spec.Archive, cmdKey string, restArgs []string, opts Options) (int, bool) {
	cliSpec, err := archive.GetCLI(cmdKey)
	if err != nil {
		if errors.Is(err, spec.ErrNotFound) {
			return 0, false
		}
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus: load cli spec %q: %v\n", cmdKey, err)
		return 1, true
	}
	apiSpec, err := archive.GetAPI(cliSpec.APIMethodID)
	if err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus: load api spec %q: %v\n", cliSpec.APIMethodID, err)
		return 1, true
	}

	params, code := bindArgsAndFlags(cliSpec, restArgs, opts)
	if code != 0 {
		return code, true
	}

	baseURL := strings.TrimRight(apiSpec.BaseURL, "/")
	if opts.BaseURLOverride != "" {
		baseURL = strings.TrimRight(opts.BaseURLOverride, "/")
	}

	if cliSpec.ResponseKey == "" {
		u, err := buildURL(baseURL, apiSpec, params, "")
		if err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus %s: %v\n", cmdKey, err)
			return 2, true
		}
		var out map[string]any
		if err := opts.Client.DoJSON(ctx, apiSpec.HTTPMethod, u, nil, &out); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus %s: %v\n", cmdKey, err)
			return 1, true
		}
		if err := output.WriteColumns(opts.Stdout, out, opts.Format, opts.Filter, "yaml", toOutputCols(cliSpec.Columns)); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus %s: %v\n", cmdKey, err)
			return 1, true
		}
		return 0, true
	}

	var all []map[string]any
	pageToken := ""
	for {
		u, err := buildURL(baseURL, apiSpec, params, pageToken)
		if err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus %s: %v\n", cmdKey, err)
			return 2, true
		}
		var page map[string]any
		if err := opts.Client.DoJSON(ctx, apiSpec.HTTPMethod, u, nil, &page); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus %s: %v\n", cmdKey, err)
			return 1, true
		}

		if strings.HasPrefix(cliSpec.ResponseKey, "aggregated:") {
			subKey := strings.TrimPrefix(cliSpec.ResponseKey, "aggregated:")
			if itemsMap, ok := page["items"].(map[string]any); ok {
				scopes := make([]string, 0, len(itemsMap))
				for k := range itemsMap {
					scopes = append(scopes, k)
				}
				sort.Strings(scopes)
				for _, sc := range scopes {
					if bucket, ok := itemsMap[sc].(map[string]any); ok {
						if list, ok := bucket[subKey].([]any); ok {
							for _, raw := range list {
								if m, ok := raw.(map[string]any); ok {
									all = append(all, m)
								}
							}
						}
					}
				}
			}
		} else if list, ok := page[cliSpec.ResponseKey].([]any); ok {
			for _, raw := range list {
				if m, ok := raw.(map[string]any); ok {
					all = append(all, m)
				}
			}
		}

		next, _ := page["nextPageToken"].(string)
		if next == "" {
			break
		}
		pageToken = next
	}

	if err := output.WriteColumns(opts.Stdout, all, opts.Format, opts.Filter, "table", toOutputCols(cliSpec.Columns)); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus %s: %v\n", cmdKey, err)
		return 1, true
	}
	return 0, true
}

func toOutputCols(cols []spec.ColumnSpec) []output.Column {
	out := make([]output.Column, len(cols))
	for i, c := range cols {
		out[i] = output.Column{Header: c.Header, Field: c.Field, Transform: c.Transform}
	}
	return out
}

func bindArgsAndFlags(cliSpec *spec.CLISpec, args []string, opts Options) (map[string]string, int) {
	params := make(map[string]string)
	if opts.Project != "" {
		params["project"] = opts.Project
	}
	if opts.DefaultZone != "" {
		params["zone"] = opts.DefaultZone
	}
	if opts.DefaultRegion != "" {
		params["region"] = opts.DefaultRegion
	}

	allowedFlags := make(map[string]spec.FlagSpec, len(cliSpec.Flags))
	for _, f := range cliSpec.Flags {
		allowedFlags[f.Name] = f
	}

	var posArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			posArgs = append(posArgs, a)
			continue
		}
		name := a[2:]
		val := ""
		hasEq := false
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			val = name[eq+1:]
			name = name[:eq]
			hasEq = true
		}
		fs, ok := allowedFlags[name]
		if !ok {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus %s: unknown flag --%s\n", cliSpec.Command, name)
			return nil, 2
		}
		if fs.Type == "bool" {
			if hasEq {
				params[name] = val
			} else {
				params[name] = "true"
			}
			continue
		}
		if !hasEq {
			if i+1 >= len(args) {
				_, _ = fmt.Fprintf(opts.Stderr, "gstratus %s: flag --%s requires a value\n", cliSpec.Command, name)
				return nil, 2
			}
			i++
			val = args[i]
		}
		params[name] = val
	}

	if len(posArgs) > len(cliSpec.Args) {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus %s: unexpected argument %q\n", cliSpec.Command, posArgs[len(cliSpec.Args)])
		return nil, 2
	}
	for i, aSpec := range cliSpec.Args {
		if i < len(posArgs) {
			params[aSpec.Name] = posArgs[i]
		} else if aSpec.Required {
			_, _ = fmt.Fprintf(opts.Stderr, "usage: %s\n", cliSpec.Usage)
			return nil, 2
		}
	}
	for _, f := range cliSpec.Flags {
		if params[f.Name] == "" && f.Default != "" {
			params[f.Name] = f.Default
		}
		if f.Required && params[f.Name] == "" {
			_, _ = fmt.Fprintf(opts.Stderr, "error: --%s is required\nusage: %s\n", f.Name, cliSpec.Usage)
			return nil, 2
		}
	}
	return params, 0
}

func buildURL(baseURL string, apiSpec *spec.APISpec, params map[string]string, pageToken string) (string, error) {
	path := strings.TrimLeft(apiSpec.Path, "/")
	q := url.Values{}

	// Sort parameter names for deterministic query string ordering.
	pNames := make([]string, 0, len(apiSpec.Parameters))
	for k := range apiSpec.Parameters {
		pNames = append(pNames, k)
	}
	sort.Strings(pNames)

	for _, name := range pNames {
		p := apiSpec.Parameters[name]
		val := params[name]
		if p.Required && val == "" {
			return "", fmt.Errorf("missing required parameter %q", name)
		}
		switch p.Location {
		case "path":
			path = strings.ReplaceAll(path, "{+"+name+"}", val)
			path = strings.ReplaceAll(path, "{"+name+"}", url.PathEscape(val))
		case "query":
			if val != "" {
				q.Set(name, val)
			}
		}
	}
	if pageToken != "" {
		q.Set("pageToken", pageToken)
	}

	u := baseURL + "/" + path
	if enc := q.Encode(); enc != "" {
		u += "?" + enc
	}
	return u, nil
}
