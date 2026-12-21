package storage

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/tonymet/gstratus/internal/output"
	"github.com/tonymet/gstratus/internal/transport"
)

const DefaultBaseURL = "https://storage.googleapis.com"

// Options configures Cloud Storage command execution.
type Options struct {
	BaseURL string
	Project string
	Format  string
	Filter  string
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

// Run executes `gstratus storage <ls|cp|rm|buckets list>`.
func Run(ctx context.Context, args []string, opts Options) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus storage <ls|cp|rm|buckets> [ARGS]")
		return 2
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "buckets":
		if len(rest) == 1 && rest[0] == "list" {
			return runBucketsList(ctx, opts)
		}
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus: command \"storage buckets %s\" is not implemented in v0.2\n", strings.Join(rest, " "))
		return 2
	case "ls":
		return runLS(ctx, rest, opts)
	case "cp":
		return runCP(ctx, rest, opts)
	case "rm":
		return runRM(ctx, rest, opts)
	default:
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus: command \"storage %s\" is not implemented in v0.2\n", sub)
		return 2
	}
}

func parseGSURI(s string) (bucket, object string, ok bool) {
	if !strings.HasPrefix(s, "gs://") {
		return "", "", false
	}
	trimmed := strings.TrimPrefix(s, "gs://")
	if idx := strings.IndexByte(trimmed, '/'); idx >= 0 {
		return trimmed[:idx], trimmed[idx+1:], true
	}
	return trimmed, "", true
}

func runBucketsList(ctx context.Context, opts Options) int {
	if opts.Project == "" {
		_, _ = fmt.Fprintln(opts.Stderr, "error: --project or configured core/project is required")
		return 2
	}
	var all []map[string]any
	pageToken := ""
	for {
		u := fmt.Sprintf("%s/storage/v1/b?project=%s", opts.baseURL(), url.QueryEscape(opts.Project))
		if pageToken != "" {
			u += "&pageToken=" + url.QueryEscape(pageToken)
		}
		var resp struct {
			Items         []map[string]any `json:"items"`
			NextPageToken string           `json:"nextPageToken"`
		}
		if err := opts.Client.DoJSON(ctx, http.MethodGet, u, nil, &resp); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus storage buckets list: %v\n", err)
			return 1
		}
		all = append(all, resp.Items...)
		if resp.NextPageToken == "" {
			break
		}
		pageToken = resp.NextPageToken
	}
	if err := output.Write(opts.Stdout, all, opts.Format, opts.Filter, "table", []string{"name", "location", "storageClass", "timeCreated"}); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus storage buckets list: %v\n", err)
		return 1
	}
	return 0
}

func runLS(ctx context.Context, args []string, opts Options) int {
	if len(args) == 0 {
		return runBucketsList(ctx, opts)
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus storage ls [gs://BUCKET[/PREFIX]]")
		return 2
	}
	bucket, prefix, ok := parseGSURI(args[0])
	if !ok || bucket == "" {
		_, _ = fmt.Fprintf(opts.Stderr, "error: expected gs://BUCKET[/PREFIX], got %q\n", args[0])
		return 2
	}

	var all []map[string]any
	pageToken := ""
	for {
		q := url.Values{}
		if prefix != "" {
			q.Set("prefix", prefix)
		}
		q.Set("delimiter", "/")
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}
		u := fmt.Sprintf("%s/storage/v1/b/%s/o?%s", opts.baseURL(), url.PathEscape(bucket), q.Encode())
		var resp struct {
			Items         []map[string]any `json:"items"`
			Prefixes      []string         `json:"prefixes"`
			NextPageToken string           `json:"nextPageToken"`
		}
		if err := opts.Client.DoJSON(ctx, http.MethodGet, u, nil, &resp); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus storage ls: %v\n", err)
			return 1
		}
		for _, p := range resp.Prefixes {
			all = append(all, map[string]any{
				"uri":  fmt.Sprintf("gs://%s/%s", bucket, p),
				"name": p,
				"size": "",
			})
		}
		for _, it := range resp.Items {
			name, _ := it["name"].(string)
			it["uri"] = fmt.Sprintf("gs://%s/%s", bucket, name)
			all = append(all, it)
		}
		if resp.NextPageToken == "" {
			break
		}
		pageToken = resp.NextPageToken
	}

	if opts.Format == "" {
		for _, it := range all {
			_, _ = fmt.Fprintln(opts.Stdout, it["uri"])
		}
		return 0
	}
	if err := output.Write(opts.Stdout, all, opts.Format, opts.Filter, "table", []string{"uri", "size", "updated"}); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus storage ls: %v\n", err)
		return 1
	}
	return 0
}

func runCP(ctx context.Context, args []string, opts Options) int {
	if len(args) != 2 {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus storage cp SRC DST")
		return 2
	}
	src, dst := args[0], args[1]
	srcBucket, srcObj, srcIsGS := parseGSURI(src)
	dstBucket, dstObj, dstIsGS := parseGSURI(dst)

	switch {
	case !srcIsGS && dstIsGS:
		// Upload local file or '-' stdin -> gs://bucket/object
		if dstBucket == "" {
			_, _ = fmt.Fprintln(opts.Stderr, "error: destination bucket is required")
			return 2
		}
		if dstObj == "" || strings.HasSuffix(dstObj, "/") {
			base := filepath.Base(src)
			if src == "-" {
				base = "stdin"
			}
			dstObj += base
		}
		var r io.Reader
		if src == "-" {
			r = opts.Stdin
		} else {
			f, err := os.Open(src)
			if err != nil {
				_, _ = fmt.Fprintf(opts.Stderr, "gstratus storage cp: open %s: %v\n", src, err)
				return 1
			}
			defer func() { _ = f.Close() }()
			r = f
		}
		u := fmt.Sprintf("%s/upload/storage/v1/b/%s/o?uploadType=media&name=%s", opts.baseURL(), url.PathEscape(dstBucket), url.QueryEscape(dstObj))
		body, err := opts.Client.DoStream(ctx, http.MethodPost, u, r, "application/octet-stream")
		if err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus storage cp: upload: %v\n", err)
			return 1
		}
		_ = body.Close()
		_, _ = fmt.Fprintf(opts.Stderr, "Copied %s to gs://%s/%s.\n", src, dstBucket, dstObj)
		return 0

	case srcIsGS && !dstIsGS:
		// Download gs://bucket/object -> local file or '-' stdout
		if srcBucket == "" || srcObj == "" {
			_, _ = fmt.Fprintln(opts.Stderr, "error: source must be gs://BUCKET/OBJECT")
			return 2
		}
		u := fmt.Sprintf("%s/storage/v1/b/%s/o/%s?alt=media", opts.baseURL(), url.PathEscape(srcBucket), url.PathEscape(srcObj))
		rc, err := opts.Client.DoStream(ctx, http.MethodGet, u, nil, "")
		if err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus storage cp: download: %v\n", err)
			return 1
		}
		defer func() { _ = rc.Close() }()

		var w io.Writer
		if dst == "-" {
			w = opts.Stdout
		} else {
			if info, statErr := os.Stat(dst); statErr == nil && info.IsDir() {
				dst = filepath.Join(dst, filepath.Base(srcObj))
			}
			f, err := os.Create(dst)
			if err != nil {
				_, _ = fmt.Fprintf(opts.Stderr, "gstratus storage cp: create %s: %v\n", dst, err)
				return 1
			}
			defer func() { _ = f.Close() }()
			w = f
		}
		if _, err := io.Copy(w, rc); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "gstratus storage cp: copy: %v\n", err)
			return 1
		}
		if dst != "-" {
			_, _ = fmt.Fprintf(opts.Stderr, "Copied gs://%s/%s to %s.\n", srcBucket, srcObj, dst)
		}
		return 0

	default:
		_, _ = fmt.Fprintln(opts.Stderr, "gstratus storage cp: only local<->gs:// transfers are supported in v0.2")
		return 2
	}
}

func runRM(ctx context.Context, args []string, opts Options) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		_, _ = fmt.Fprintln(opts.Stderr, "usage: gstratus storage rm gs://BUCKET/OBJECT")
		return 2
	}
	bucket, obj, ok := parseGSURI(args[0])
	if !ok || bucket == "" || obj == "" {
		_, _ = fmt.Fprintf(opts.Stderr, "error: expected gs://BUCKET/OBJECT, got %q\n", args[0])
		return 2
	}
	u := fmt.Sprintf("%s/storage/v1/b/%s/o/%s", opts.baseURL(), url.PathEscape(bucket), url.PathEscape(obj))
	if err := opts.Client.DoJSON(ctx, http.MethodDelete, u, nil, nil); err != nil {
		_, _ = fmt.Fprintf(opts.Stderr, "gstratus storage rm: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(opts.Stderr, "Removed gs://%s/%s.\n", bucket, obj)
	return 0
}
