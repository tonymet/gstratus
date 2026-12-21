package run

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tonymet/gstratus/internal/output"
	"github.com/tonymet/gstratus/internal/transport"
)

const DefaultBaseURL = "https://run.googleapis.com"

// Options configures Cloud Run v2 command execution.
type Options struct {
	BaseURL string
	Project string
	Region  string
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

// Run executes `gstratus run <services ...|deploy ...>`.
func Run(ctx context.Context, args []string, opts Options) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus run <services|deploy> [ARGS]")
		return 2
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "services":
		return runServices(ctx, rest, opts)
	case "deploy":
		return runDeploy(ctx, rest, opts)
	default:
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus: command \"run %s\" is not implemented in v0.2\n", sub)
		return 2
	}
}

func runServices(ctx context.Context, args []string, opts Options) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus run services <list|describe|delete> [ARGS]")
		return 2
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "list":
		return runServicesList(ctx, rest, opts)
	case "describe":
		return runServicesDescribe(ctx, rest, opts)
	case "delete":
		return runServicesDelete(ctx, rest, opts)
	default:
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus: command \"run services %s\" is not implemented in v0.2\n", sub)
		return 2
	}
}

func parseRegionFlag(args []string, defaultRegion string) (region string, rest []string, err error) {
	region = defaultRegion
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "--region=") {
			region = strings.TrimPrefix(a, "--region=")
		} else if a == "--region" && i+1 < len(args) {
			i++
			region = args[i]
		} else {
			rest = append(rest, a)
		}
	}
	return region, rest, nil
}

func runServicesList(ctx context.Context, args []string, opts Options) int {
	region, rest, _ := parseRegionFlag(args, opts.Region)
	if len(rest) > 0 {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus run services list: unexpected argument %q\n", rest[0])
		return 2
	}
	if opts.Project == "" {
		_, _ = fmt.Fprintln(opts.Stderr, "error: --project or configured core/project is required")
		return 2
	}
	if region == "" {
		region = "-"
	}

	var all []map[string]any
	pageToken := ""
	for {
		u := fmt.Sprintf("%s/v2/projects/%s/locations/%s/services", opts.baseURL(), url.PathEscape(opts.Project), url.PathEscape(region))
		if pageToken != "" {
			u += "?pageToken=" + url.QueryEscape(pageToken)
		}
		var resp struct {
			Services      []map[string]any `json:"services"`
			NextPageToken string           `json:"nextPageToken"`
		}
		if err := opts.Client.DoJSON(ctx, http.MethodGet, u, nil, &resp); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus run services list: %v\n", err)
			return 1
		}
		all = append(all, resp.Services...)
		if resp.NextPageToken == "" {
			break
		}
		pageToken = resp.NextPageToken
	}

	if err := output.Write(opts.Stdout, all, opts.Format, opts.Filter, "table", []string{"name", "uri", "lastModifier", "updateTime"}); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus run services list: %v\n", err)
		return 1
	}
	return 0
}

func runServicesDescribe(ctx context.Context, args []string, opts Options) int {
	region, rest, _ := parseRegionFlag(args, opts.Region)
	if len(rest) != 1 || strings.HasPrefix(rest[0], "-") {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus run services describe SERVICE [--region=REGION]")
		return 2
	}
	if opts.Project == "" || region == "" {
		_, _ = fmt.Fprintln(opts.Stderr, "error: --project and --region (or run/region) are required")
		return 2
	}
	u := fmt.Sprintf("%s/v2/projects/%s/locations/%s/services/%s", opts.baseURL(), url.PathEscape(opts.Project), url.PathEscape(region), url.PathEscape(rest[0]))
	var out map[string]any
	if err := opts.Client.DoJSON(ctx, http.MethodGet, u, nil, &out); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus run services describe: %v\n", err)
		return 1
	}
	if err := output.Write(opts.Stdout, out, opts.Format, opts.Filter, "yaml", nil); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus run services describe: %v\n", err)
		return 1
	}
	return 0
}

func runServicesDelete(ctx context.Context, args []string, opts Options) int {
	region, rest, _ := parseRegionFlag(args, opts.Region)
	if len(rest) != 1 || strings.HasPrefix(rest[0], "-") {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus run services delete SERVICE [--region=REGION]")
		return 2
	}
	if opts.Project == "" || region == "" {
		_, _ = fmt.Fprintln(opts.Stderr, "error: --project and --region (or run/region) are required")
		return 2
	}
	svc := rest[0]
	if !opts.Quiet {
		_, _ = fmt.Fprintf(opts.Stderr, "Delete Cloud Run service [%s] in [%s]? (y/N): ", svc, region)
		line, _ := bufio.NewReader(opts.Stdin).ReadString('\n')
		if ans := strings.ToLower(strings.TrimSpace(line)); ans != "y" && ans != "yes" {
			_, _ = fmt.Fprintln(opts.Stderr, "Aborted.")
			return 1
		}
	}
	u := fmt.Sprintf("%s/v2/projects/%s/locations/%s/services/%s", opts.baseURL(), url.PathEscape(opts.Project), url.PathEscape(region), url.PathEscape(svc))
	var op map[string]any
	if err := opts.Client.DoJSON(ctx, http.MethodDelete, u, nil, &op); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus run services delete: %v\n", err)
		return 1
	}
	if opName, _ := op["name"].(string); opName != "" {
		if _, err := opts.Client.PollOperation(ctx, opts.baseURL()+"/v2/"+opName, 300*time.Millisecond); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus run services delete: %v\n", err)
			return 1
		}
	}
	_, _ = fmt.Fprintf(opts.Stderr, "Deleted service [%s].\n", svc)
	return 0
}

func runDeploy(ctx context.Context, args []string, opts Options) int {
	region, rest, _ := parseRegionFlag(args, opts.Region)
	var service, image string
	var port int
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch {
		case strings.HasPrefix(a, "--image="):
			image = strings.TrimPrefix(a, "--image=")
		case a == "--image" && i+1 < len(rest):
			i++
			image = rest[i]
		case strings.HasPrefix(a, "--port="):
			port, _ = strconv.Atoi(strings.TrimPrefix(a, "--port="))
		case a == "--port" && i+1 < len(rest):
			i++
			port, _ = strconv.Atoi(rest[i])
		case strings.HasPrefix(a, "-"):
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus run deploy: unknown flag %q\n", a)
			return 2
		default:
			if service != "" {
				_, _ = fmt.Fprintf(opts.Stderr, "gstratus run deploy: unexpected argument %q\n", a)
				return 2
			}
			service = a
		}
	}
	if service == "" || image == "" || opts.Project == "" || region == "" {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus run deploy SERVICE --image=IMAGE --region=REGION")
		return 2
	}

	container := map[string]any{"image": image}
	if port > 0 {
		container["ports"] = []map[string]any{{"containerPort": port}}
	}
	svcBody := map[string]any{
		"template": map[string]any{
			"containers": []map[string]any{container},
		},
	}

	getURL := fmt.Sprintf("%s/v2/projects/%s/locations/%s/services/%s", opts.baseURL(), url.PathEscape(opts.Project), url.PathEscape(region), url.PathEscape(service))
	var existing map[string]any
	err := opts.Client.DoJSON(ctx, http.MethodGet, getURL, nil, &existing)

	var op map[string]any
	var apiErr *transport.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
		createURL := fmt.Sprintf("%s/v2/projects/%s/locations/%s/services?serviceId=%s", opts.baseURL(), url.PathEscape(opts.Project), url.PathEscape(region), url.QueryEscape(service))
		err = opts.Client.DoJSON(ctx, http.MethodPost, createURL, svcBody, &op)
	} else if err == nil {
		err = opts.Client.DoJSON(ctx, http.MethodPatch, getURL, svcBody, &op)
	}
	if err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus run deploy: %v\n", err)
		return 1
	}

	var result any = op
	if opName, _ := op["name"].(string); opName != "" {
		finalOp, pollErr := opts.Client.PollOperation(ctx, opts.baseURL()+"/v2/"+opName, 300*time.Millisecond)
		if pollErr != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus run deploy: %v\n", pollErr)
			return 1
		}
		if resp, ok := finalOp["response"]; ok {
			result = resp
		}
	}
	if err := output.Write(opts.Stdout, result, opts.Format, opts.Filter, "yaml", nil); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus run deploy: %v\n", err)
		return 1
	}
	return 0
}
