package compute

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/tonymet/gstratus/internal/output"
	"github.com/tonymet/gstratus/internal/transport"
)

const DefaultBaseURL = "https://compute.googleapis.com"

// Options configures Compute Engine command execution.
type Options struct {
	BaseURL      string
	Project      string
	DefaultZone  string
	Format       string
	Filter       string
	Quiet        bool
	PollInterval time.Duration
	Client       *transport.Client
	Stdin        io.Reader
	Stdout       io.Writer
	Stderr       io.Writer
}

func (o *Options) baseURL() string {
	if o.BaseURL != "" {
		return strings.TrimRight(o.BaseURL, "/")
	}
	return DefaultBaseURL
}

// Run executes `gstratus compute instances <list|describe|start|stop|delete>`.
func Run(ctx context.Context, args []string, opts Options) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus compute instances <list|describe|start|stop|delete> [ARGS]")
		return 2
	}
	if args[0] != "instances" {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus: command \"compute %s\" is not implemented in v0.2\n", args[0])
		return 2
	}
	if len(args) < 2 {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus compute instances <list|describe|start|stop|delete> [ARGS]")
		return 2
	}
	sub := args[1]
	rest := args[2:]

	switch sub {
	case "list":
		return runInstancesList(ctx, rest, opts)
	case "describe":
		return runInstancesDescribe(ctx, rest, opts)
	case "start":
		return runInstancesAction(ctx, "start", http.MethodPost, rest, opts)
	case "stop":
		return runInstancesAction(ctx, "stop", http.MethodPost, rest, opts)
	case "delete":
		return runInstancesAction(ctx, "delete", http.MethodDelete, rest, opts)
	default:
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus: command \"compute instances %s\" is not implemented in v0.2\n", sub)
		return 2
	}
}

func parseZoneFlag(args []string, defaultZone string) (zone string, rest []string) {
	zone = defaultZone
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case strings.HasPrefix(a, "--zone="):
			zone = strings.TrimPrefix(a, "--zone=")
		case a == "--zone" && i+1 < len(args):
			i++
			zone = args[i]
		case strings.HasPrefix(a, "--zones="):
			zone = strings.TrimPrefix(a, "--zones=")
		case a == "--zones" && i+1 < len(args):
			i++
			zone = args[i]
		default:
			rest = append(rest, a)
		}
	}
	return zone, rest
}

func runInstancesList(ctx context.Context, args []string, opts Options) int {
	zone, rest := parseZoneFlag(args, "")
	if len(rest) > 0 {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus compute instances list: unexpected argument %q\n", rest[0])
		return 2
	}
	if opts.Project == "" {
		_, _ = fmt.Fprintln(opts.Stderr, "error: --project or configured core/project is required")
		return 2
	}

	var all []map[string]any
	pageToken := ""
	for {
		var u string
		if zone != "" {
			u = fmt.Sprintf("%s/compute/v1/projects/%s/zones/%s/instances", opts.baseURL(), url.PathEscape(opts.Project), url.PathEscape(zone))
		} else {
			u = fmt.Sprintf("%s/compute/v1/projects/%s/aggregated/instances", opts.baseURL(), url.PathEscape(opts.Project))
		}
		if pageToken != "" {
			u += "?pageToken=" + url.QueryEscape(pageToken)
		}

		if zone != "" {
			var resp struct {
				Items         []map[string]any `json:"items"`
				NextPageToken string           `json:"nextPageToken"`
			}
			if err := opts.Client.DoJSON(ctx, http.MethodGet, u, nil, &resp); err != nil {
				_, _ = fmt.Fprintf(opts.Stderr, "gstratus compute instances list: %v\n", err)
				return 1
			}
			for _, it := range resp.Items {
				enrichInstance(it)
				all = append(all, it)
			}
			if resp.NextPageToken == "" {
				break
			}
			pageToken = resp.NextPageToken
		} else {
			var resp struct {
				Items map[string]struct {
					Instances []map[string]any `json:"instances"`
				} `json:"items"`
				NextPageToken string `json:"nextPageToken"`
			}
			if err := opts.Client.DoJSON(ctx, http.MethodGet, u, nil, &resp); err != nil {
				_, _ = fmt.Fprintf(opts.Stderr, "gstratus compute instances list: %v\n", err)
				return 1
			}
			scopes := make([]string, 0, len(resp.Items))
			for k := range resp.Items {
				scopes = append(scopes, k)
			}
			sort.Strings(scopes)
			for _, sc := range scopes {
				for _, it := range resp.Items[sc].Instances {
					enrichInstance(it)
					all = append(all, it)
				}
			}
			if resp.NextPageToken == "" {
				break
			}
			pageToken = resp.NextPageToken
		}
	}

	if opts.Format == "" || strings.EqualFold(opts.Format, "table") {
		if err := writeInstancesTable(opts.Stdout, all, opts.Filter); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus compute instances list: %v\n", err)
			return 1
		}
		return 0
	}

	if err := output.Write(opts.Stdout, all, opts.Format, opts.Filter, "table", []string{"name", "zoneShort", "machineShort", "preemptible", "internalIp", "externalIp", "status"}); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus compute instances list: %v\n", err)
		return 1
	}
	return 0
}

func writeInstancesTable(w io.Writer, items []map[string]any, filterStr string) error {
	pred, err := output.ParseFilter(filterStr)
	if err != nil {
		return err
	}
	var filtered []map[string]any
	for _, it := range items {
		if pred(it) {
			filtered = append(filtered, it)
		}
	}
	if len(filtered) == 0 {
		return nil
	}

	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "NAME\tZONE\tMACHINE_TYPE\tPREEMPTIBLE\tINTERNAL_IP\tEXTERNAL_IP\tSTATUS")
	for _, it := range filtered {
		name, _ := it["name"].(string)
		zone, _ := it["zoneShort"].(string)
		machine, _ := it["machineShort"].(string)
		preemptible, _ := it["preemptible"].(string)
		internalIP, _ := it["internalIp"].(string)
		status, _ := it["status"].(string)
		extIPs, _ := it["externalIps"].([]string)

		firstExt := ""
		if len(extIPs) > 0 {
			firstExt = extIPs[0]
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", name, zone, machine, preemptible, internalIP, firstExt, status)
		for _, extra := range extIPs[min(1, len(extIPs)):] {
			_, _ = fmt.Fprintf(tw, "\t\t\t\t\t%s\t\n", extra)
		}
	}
	return tw.Flush()
}

func enrichInstance(it map[string]any) {
	if z, _ := it["zone"].(string); z != "" {
		it["zoneShort"] = lastSegment(z)
	}
	if mt, _ := it["machineType"].(string); mt != "" {
		it["machineShort"] = lastSegment(mt)
	}
	if sched, ok := it["scheduling"].(map[string]any); ok {
		if pre, _ := sched["preemptible"].(bool); pre {
			it["preemptible"] = "true"
		}
	}

	var internalIPs, externalIPs []string
	if nics, ok := it["networkInterfaces"].([]any); ok {
		for _, rawNIC := range nics {
			nic, ok := rawNIC.(map[string]any)
			if !ok {
				continue
			}
			if ip, _ := nic["networkIP"].(string); ip != "" {
				internalIPs = append(internalIPs, ip)
			}
			if acs, ok := nic["accessConfigs"].([]any); ok {
				for _, rawAC := range acs {
					if ac, ok := rawAC.(map[string]any); ok {
						if natIP, _ := ac["natIP"].(string); natIP != "" {
							externalIPs = append(externalIPs, natIP)
						}
					}
				}
			}
			if v6s, ok := nic["ipv6AccessConfigs"].([]any); ok {
				for _, rawV6 := range v6s {
					if v6, ok := rawV6.(map[string]any); ok {
						addr, _ := v6["externalIpv6"].(string)
						if addr == "" {
							continue
						}
						if pfx, ok := v6["externalIpv6PrefixLength"].(float64); ok && pfx > 0 {
							addr = fmt.Sprintf("%s/%d", addr, int(pfx))
						}
						externalIPs = append(externalIPs, addr)
					}
				}
			}
		}
	}
	it["internalIp"] = strings.Join(internalIPs, ",")
	it["externalIps"] = externalIPs
	it["externalIp"] = strings.Join(externalIPs, ",")
}

func lastSegment(s string) string {
	if idx := strings.LastIndexByte(s, '/'); idx >= 0 {
		return s[idx+1:]
	}
	return s
}

func runInstancesDescribe(ctx context.Context, args []string, opts Options) int {
	zone, rest := parseZoneFlag(args, opts.DefaultZone)
	if len(rest) != 1 || strings.HasPrefix(rest[0], "-") {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus compute instances describe INSTANCE --zone=ZONE")
		return 2
	}
	if opts.Project == "" || zone == "" {
		_, _ = fmt.Fprintln(opts.Stderr, "error: --project and --zone (or compute/zone) are required")
		return 2
	}
	u := fmt.Sprintf("%s/compute/v1/projects/%s/zones/%s/instances/%s", opts.baseURL(), url.PathEscape(opts.Project), url.PathEscape(zone), url.PathEscape(rest[0]))
	var out map[string]any
	if err := opts.Client.DoJSON(ctx, http.MethodGet, u, nil, &out); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus compute instances describe: %v\n", err)
		return 1
	}
	if err := output.Write(opts.Stdout, out, opts.Format, opts.Filter, "yaml", nil); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus compute instances describe: %v\n", err)
		return 1
	}
	return 0
}

func runInstancesAction(ctx context.Context, action, method string, args []string, opts Options) int {
	zone, rest := parseZoneFlag(args, opts.DefaultZone)
	if len(rest) != 1 || strings.HasPrefix(rest[0], "-") {
		_, _ = fmt.Fprintf(opts.Stderr, "usage: gstratus compute instances %s INSTANCE --zone=ZONE\n", action)
		return 2
	}
	if opts.Project == "" || zone == "" {
		_, _ = fmt.Fprintln(opts.Stderr, "error: --project and --zone (or compute/zone) are required")
		return 2
	}
	instance := rest[0]
	if action == "delete" && !opts.Quiet {
		_, _ = fmt.Fprintf(opts.Stderr, "Delete instance [%s] in zone [%s]? (y/N): ", instance, zone)
		line, _ := bufio.NewReader(opts.Stdin).ReadString('\n')
		if ans := strings.ToLower(strings.TrimSpace(line)); ans != "y" && ans != "yes" {
			_, _ = fmt.Fprintln(opts.Stderr, "Aborted.")
			return 1
		}
	}

	u := fmt.Sprintf("%s/compute/v1/projects/%s/zones/%s/instances/%s", opts.baseURL(), url.PathEscape(opts.Project), url.PathEscape(zone), url.PathEscape(instance))
	if action != "delete" {
		u += "/" + action
	}
	var op map[string]any
	if err := opts.Client.DoJSON(ctx, method, u, nil, &op); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus compute instances %s: %v\n", action, err)
		return 1
	}
	if opName, _ := op["name"].(string); opName != "" {
		if err := pollZoneOperation(ctx, opts, zone, opName); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus compute instances %s: %v\n", action, err)
			return 1
		}
	}
	_, _ = fmt.Fprintf(opts.Stderr, "Instance [%s] %s completed.\n", instance, action)
	return 0
}

func pollZoneOperation(ctx context.Context, opts Options, zone, opName string) error {
	interval := opts.PollInterval
	if interval <= 0 {
		interval = 500 * time.Millisecond
	}
	opURL := fmt.Sprintf("%s/compute/v1/projects/%s/zones/%s/operations/%s", opts.baseURL(), url.PathEscape(opts.Project), url.PathEscape(zone), url.PathEscape(opName))
	for {
		var op map[string]any
		if err := opts.Client.DoJSON(ctx, http.MethodGet, opURL, nil, &op); err != nil {
			return err
		}
		if status, _ := op["status"].(string); status == "DONE" {
			if errObj, ok := op["error"]; ok && errObj != nil {
				b, _ := json.Marshal(errObj)
				return fmt.Errorf("operation failed: %s", string(b))
			}
			return nil
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
