package secrets

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/tonymet/gstratus/internal/output"
	"github.com/tonymet/gstratus/internal/transport"
)

const DefaultBaseURL = "https://secretmanager.googleapis.com"

// Options configures Secret Manager command execution.
type Options struct {
	BaseURL string
	Project string
	Format  string
	Filter  string
	Quiet   bool
	Client  *transport.Client
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
}

func (o *Options) baseURL() string {
	if o.BaseURL != "" {
		return strings.TrimRight(o.BaseURL, "/")
	}
	return DefaultBaseURL
}

// Run executes `gstratus secrets <list|describe|create|delete|versions ...>`.
func Run(ctx context.Context, args []string, opts Options) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus secrets <list|describe|create|delete|versions> [ARGS]")
		return 2
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "list":
		return runList(ctx, rest, opts)
	case "describe":
		return runDescribe(ctx, rest, opts)
	case "create":
		return runCreate(ctx, rest, opts)
	case "delete":
		return runDelete(ctx, rest, opts)
	case "versions":
		return runVersions(ctx, rest, opts)
	default:
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus: command \"secrets %s\" is not implemented in v0.1\n", sub)
		return 2
	}
}

func requireProject(opts Options) (string, bool) {
	if opts.Project == "" {
		_, _ = fmt.Fprintln(opts.Stderr, "error: --project or configured core/project is required")
		return "", false
	}
	return opts.Project, true
}

func secretResourceName(project, secret string) (string, error) {
	if strings.HasPrefix(secret, "projects/") {
		return secret, nil
	}
	if project == "" {
		return "", fmt.Errorf("--project or configured core/project is required")
	}
	return fmt.Sprintf("projects/%s/secrets/%s", project, secret), nil
}

func runList(ctx context.Context, args []string, opts Options) int {
	var limit, pageSize int
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case strings.HasPrefix(a, "--limit="):
			limit, _ = strconv.Atoi(strings.TrimPrefix(a, "--limit="))
		case a == "--limit" && i+1 < len(args):
			i++
			limit, _ = strconv.Atoi(args[i])
		case strings.HasPrefix(a, "--page-size="):
			pageSize, _ = strconv.Atoi(strings.TrimPrefix(a, "--page-size="))
		case a == "--page-size" && i+1 < len(args):
			i++
			pageSize, _ = strconv.Atoi(args[i])
		default:
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets list: unknown argument %q\n", a)
			return 2
		}
	}
	proj, ok := requireProject(opts)
	if !ok {
		return 2
	}

	var all []map[string]any
	pageToken := ""
	for {
		u := fmt.Sprintf("%s/v1/projects/%s/secrets", opts.baseURL(), url.PathEscape(proj))
		q := url.Values{}
		if pageSize > 0 {
			q.Set("pageSize", strconv.Itoa(pageSize))
		}
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}
		if enc := q.Encode(); enc != "" {
			u += "?" + enc
		}
		var resp struct {
			Secrets       []map[string]any `json:"secrets"`
			NextPageToken string           `json:"nextPageToken"`
		}
		if err := opts.Client.DoJSON(ctx, http.MethodGet, u, nil, &resp); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets list: %v\n", err)
			return 1
		}
		all = append(all, resp.Secrets...)
		if limit > 0 && len(all) >= limit {
			all = all[:limit]
			break
		}
		if resp.NextPageToken == "" {
			break
		}
		pageToken = resp.NextPageToken
	}

	if err := output.Write(opts.Stdout, all, opts.Format, opts.Filter, "table", []string{"name", "createTime", "replication"}); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets list: %v\n", err)
		return 1
	}
	return 0
}

func runDescribe(ctx context.Context, args []string, opts Options) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus secrets describe SECRET")
		return 2
	}
	name, err := secretResourceName(opts.Project, args[0])
	if err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "error: %v\n", err)
		return 2
	}
	u := fmt.Sprintf("%s/v1/%s", opts.baseURL(), name)
	var out map[string]any
	if err := opts.Client.DoJSON(ctx, http.MethodGet, u, nil, &out); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets describe: %v\n", err)
		return 1
	}
	if err := output.Write(opts.Stdout, out, opts.Format, opts.Filter, "yaml", nil); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets describe: %v\n", err)
		return 1
	}
	return 0
}

func runCreate(ctx context.Context, args []string, opts Options) int {
	var secretID, dataFile string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case strings.HasPrefix(a, "--data-file="):
			dataFile = strings.TrimPrefix(a, "--data-file=")
		case a == "--data-file" && i+1 < len(args):
			i++
			dataFile = args[i]
		case strings.HasPrefix(a, "-"):
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets create: unknown flag %q\n", a)
			return 2
		default:
			if secretID != "" {
				_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets create: unexpected argument %q\n", a)
				return 2
			}
			secretID = a
		}
	}
	if secretID == "" {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus secrets create SECRET [--data-file=PATH]")
		return 2
	}
	proj, ok := requireProject(opts)
	if !ok {
		return 2
	}

	u := fmt.Sprintf("%s/v1/projects/%s/secrets?secretId=%s", opts.baseURL(), url.PathEscape(proj), url.QueryEscape(secretID))
	reqBody := map[string]any{
		"replication": map[string]any{
			"automatic": map[string]any{},
		},
	}
	var created map[string]any
	if err := opts.Client.DoJSON(ctx, http.MethodPost, u, reqBody, &created); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets create: %v\n", err)
		return 1
	}

	if dataFile != "" {
		var payloadBytes []byte
		var err error
		if dataFile == "-" {
			payloadBytes, err = io.ReadAll(opts.Stdin)
		} else {
			payloadBytes, err = os.ReadFile(dataFile)
		}
		if err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets create: read --data-file: %v\n", err)
			return 1
		}
		addURL := fmt.Sprintf("%s/v1/projects/%s/secrets/%s:addVersion", opts.baseURL(), url.PathEscape(proj), url.PathEscape(secretID))
		verReq := map[string]any{
			"payload": map[string]string{
				"data": base64.StdEncoding.EncodeToString(payloadBytes),
			},
		}
		var verResp map[string]any
		if err := opts.Client.DoJSON(ctx, http.MethodPost, addURL, verReq, &verResp); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets create (addVersion): %v\n", err)
			return 1
		}
	}

	if err := output.Write(opts.Stdout, created, opts.Format, opts.Filter, "yaml", nil); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets create: %v\n", err)
		return 1
	}
	return 0
}

func runDelete(ctx context.Context, args []string, opts Options) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus secrets delete SECRET")
		return 2
	}
	name, err := secretResourceName(opts.Project, args[0])
	if err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "error: %v\n", err)
		return 2
	}
	if !opts.Quiet {
		_, _ = fmt.Fprintf(opts.Stderr, "Delete secret [%s]? (y/N): ", name)
		line, _ := bufio.NewReader(opts.Stdin).ReadString('\n')
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans != "y" && ans != "yes" {
			_, _ = fmt.Fprintln(opts.Stderr, "Aborted.")
			return 1
		}
	}
	u := fmt.Sprintf("%s/v1/%s", opts.baseURL(), name)
	if err := opts.Client.DoJSON(ctx, http.MethodDelete, u, nil, nil); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets delete: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(opts.Stderr, "Deleted secret [%s].\n", name)
	return 0
}

func runVersions(ctx context.Context, args []string, opts Options) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus secrets versions <list|access> [ARGS]")
		return 2
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "list":
		if len(rest) != 1 || strings.HasPrefix(rest[0], "-") {
			_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus secrets versions list SECRET")
			return 2
		}
		name, err := secretResourceName(opts.Project, rest[0])
		if err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "error: %v\n", err)
			return 2
		}
		u := fmt.Sprintf("%s/v1/%s/versions", opts.baseURL(), name)
		var resp struct {
			Versions []map[string]any `json:"versions"`
		}
		if err := opts.Client.DoJSON(ctx, http.MethodGet, u, nil, &resp); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets versions list: %v\n", err)
			return 1
		}
		if err := output.Write(opts.Stdout, resp.Versions, opts.Format, opts.Filter, "table", []string{"name", "state", "createTime"}); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets versions list: %v\n", err)
			return 1
		}
		return 0

	case "access":
		var version, secretID string
		for i := 0; i < len(rest); i++ {
			a := rest[i]
			switch {
			case strings.HasPrefix(a, "--secret="):
				secretID = strings.TrimPrefix(a, "--secret=")
			case a == "--secret" && i+1 < len(rest):
				i++
				secretID = rest[i]
			case strings.HasPrefix(a, "-"):
				_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets versions access: unknown flag %q\n", a)
				return 2
			default:
				if version != "" {
					_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets versions access: unexpected argument %q\n", a)
					return 2
				}
				version = a
			}
		}
		if version == "" || (secretID == "" && !strings.HasPrefix(version, "projects/")) {
			_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus secrets versions access VERSION --secret=SECRET")
			return 2
		}
		var fullName string
		if strings.HasPrefix(version, "projects/") {
			fullName = version
		} else {
			secName, err := secretResourceName(opts.Project, secretID)
			if err != nil {
				_, _ = fmt.Fprintf(opts.Stderr, "error: %v\n", err)
				return 2
			}
			fullName = fmt.Sprintf("%s/versions/%s", secName, version)
		}

		u := fmt.Sprintf("%s/v1/%s:access", opts.baseURL(), fullName)
		var resp struct {
			Name    string `json:"name"`
			Payload struct {
				Data string `json:"data"`
			} `json:"payload"`
		}
		if err := opts.Client.DoJSON(ctx, http.MethodGet, u, nil, &resp); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets versions access: %v\n", err)
			return 1
		}
		decoded, err := base64.StdEncoding.DecodeString(resp.Payload.Data)
		if err != nil {
			decoded, err = base64.URLEncoding.DecodeString(resp.Payload.Data)
		}
		if err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets versions access: decode base64: %v\n", err)
			return 1
		}
		if _, err := opts.Stdout.Write(decoded); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus secrets versions access: write stdout: %v\n", err)
			return 1
		}
		return 0

	default:
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus: command \"secrets versions %s\" is not implemented in v0.1\n", sub)
		return 2
	}
}
