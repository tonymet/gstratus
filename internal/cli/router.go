package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/tonymet/gstratus/internal/auth"
	"github.com/tonymet/gstratus/internal/commands/authcmd"
	"github.com/tonymet/gstratus/internal/commands/compute"
	"github.com/tonymet/gstratus/internal/commands/configcmd"
	"github.com/tonymet/gstratus/internal/commands/run"
	"github.com/tonymet/gstratus/internal/commands/secrets"
	"github.com/tonymet/gstratus/internal/commands/storage"
	"github.com/tonymet/gstratus/internal/config"
	"github.com/tonymet/gstratus/internal/exec"
	"github.com/tonymet/gstratus/internal/specembed"
	"github.com/tonymet/gstratus/internal/transport"
)

// RunnerConfig allows overriding endpoints in synthetic tests.
type RunnerConfig struct {
	SecretManagerBaseURL string
	StorageBaseURL       string
	RunBaseURL           string
	ComputeBaseURL       string
	AuthOpts             auth.Options
}

// Execute parses flags, loads config, and dispatches to the fast-path command router.
func Execute(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, rc *RunnerConfig) int {
	g, rest, err := ParseArgs(args)
	if err != nil {
		var uErr *UsageError
		if errors.As(err, &uErr) {
			_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
			return 2
		}
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if g.Help || len(rest) == 0 {
		printHelp(rest, stdout)
		if len(rest) == 0 && !g.Help {
			return 2
		}
		return 0
	}

	store, err := config.Load("", g.Configuration)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "gstratus: load config: %v\n", err)
		return 1
	}

	project := store.Resolve("core", "project", g.Project)
	account := store.Resolve("core", "account", g.Account)
	impersonate := store.Resolve("auth", "impersonate_service_account", g.ImpersonateSA)
	quotaProject := store.Resolve("billing", "quota_project", "")
	if quotaProject == "" {
		quotaProject = project
	}
	quiet := g.Quiet || strings.EqualFold(os.Getenv("CLOUDSDK_CORE_DISABLE_PROMPTS"), "true") || os.Getenv("CLOUDSDK_CORE_DISABLE_PROMPTS") == "1"

	authOpts := auth.Options{
		ConfigDir:       store.Dir,
		Account:         account,
		AccessTokenFile: g.AccessTokenFile,
		ImpersonateSA:   impersonate,
	}
	var smBaseURL, storageBaseURL, runBaseURL, computeBaseURL string
	if rc != nil {
		if rc.SecretManagerBaseURL != "" {
			smBaseURL = rc.SecretManagerBaseURL
		}
		if rc.StorageBaseURL != "" {
			storageBaseURL = rc.StorageBaseURL
		}
		if rc.RunBaseURL != "" {
			runBaseURL = rc.RunBaseURL
		}
		if rc.ComputeBaseURL != "" {
			computeBaseURL = rc.ComputeBaseURL
		}
		if rc.AuthOpts.TokenEndpoint != "" {
			authOpts.TokenEndpoint = rc.AuthOpts.TokenEndpoint
		}
		if rc.AuthOpts.MetadataBaseURL != "" {
			authOpts.MetadataBaseURL = rc.AuthOpts.MetadataBaseURL
		}
		if rc.AuthOpts.IAMBaseURL != "" {
			authOpts.IAMBaseURL = rc.AuthOpts.IAMBaseURL
		}
	}

	group := rest[0]
	subArgs := rest[1:]

	newClient := func() *transport.Client {
		var logWriter io.Writer
		if g.LogHTTP {
			logWriter = stderr
		}
		return &transport.Client{
			TokenFunc: func(c context.Context) (string, error) {
				return auth.ResolveAccessToken(c, authOpts)
			},
			QuotaProject: quotaProject,
			LogWriter:    logWriter,
		}
	}

	trySpecDispatch := func(groupName, baseOverride string) (int, bool) {
		if len(subArgs) < 1 {
			return 0, false
		}
		archive, closeFn, err := specembed.OpenDefault()
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "gstratus: open specs: %v\n", err)
			return 1, true
		}
		defer closeFn()
		execOpts := exec.Options{
			BaseURLOverride: baseOverride,
			Project:         project,
			DefaultZone:     store.Resolve("compute", "zone", ""),
			DefaultRegion:   store.Resolve(groupName, "region", ""),
			Format:          g.Format,
			Filter:          g.Filter,
			Client:          newClient(),
			Stdout:          stdout,
			Stderr:          stderr,
		}
		for _, depth := range []int{3, 2, 1} {
			if len(subArgs) >= depth {
				cmdKey := groupName + " " + strings.Join(subArgs[:depth], " ")
				if code, ok := exec.ExecuteSpec(ctx, archive, cmdKey, subArgs[depth:], execOpts); ok {
					return code, true
				}
			}
		}
		return 0, false
	}

	switch group {
	case "config":
		return configcmd.Run(subArgs, store, g.Format, g.Filter, stdout, stderr)
	case "auth":
		return authcmd.Run(ctx, subArgs, authOpts, g.Format, g.Filter, stdout, stderr)
	case "secrets":
		return secrets.Run(ctx, subArgs, secrets.Options{
			BaseURL: smBaseURL,
			Project: project,
			Format:  g.Format,
			Filter:  g.Filter,
			Quiet:   quiet,
			Client:  newClient(),
			Stdin:   stdin,
			Stdout:  stdout,
			Stderr:  stderr,
		})
	case "storage":
		return storage.Run(ctx, subArgs, storage.Options{
			BaseURL: storageBaseURL,
			Project: project,
			Format:  g.Format,
			Filter:  g.Filter,
			Client:  newClient(),
			Stdin:   stdin,
			Stdout:  stdout,
			Stderr:  stderr,
		})
	case "run":
		if len(subArgs) > 0 && (subArgs[0] == "services" || subArgs[0] == "deploy") {
			return run.Run(ctx, subArgs, run.Options{
				BaseURL: runBaseURL,
				Project: project,
				Region:  store.Resolve("run", "region", ""),
				Format:  g.Format,
				Filter:  g.Filter,
				Quiet:   quiet,
				Client:  newClient(),
				Stdin:   stdin,
				Stdout:  stdout,
				Stderr:  stderr,
			})
		}
		if code, ok := trySpecDispatch("run", runBaseURL); ok {
			return code
		}
		_, _ = fmt.Fprintf(stderr, "gstratus: command %q is not implemented in v0.2\n", strings.Join(rest, " "))
		return 2
	case "compute":
		if len(subArgs) > 0 && subArgs[0] == "instances" {
			return compute.Run(ctx, subArgs, compute.Options{
				BaseURL:     computeBaseURL,
				Project:     project,
				DefaultZone: store.Resolve("compute", "zone", ""),
				Format:      g.Format,
				Filter:      g.Filter,
				Quiet:       quiet,
				Client:      newClient(),
				Stdin:       stdin,
				Stdout:      stdout,
				Stderr:      stderr,
			})
		}
		if code, ok := trySpecDispatch("compute", computeBaseURL); ok {
			return code
		}
		_, _ = fmt.Fprintf(stderr, "gstratus: command %q is not implemented in v0.2\n", strings.Join(rest, " "))
		return 2
	default:
		if code, ok := trySpecDispatch(group, ""); ok {
			return code
		}
		_, _ = fmt.Fprintf(stderr, "gstratus: command %q is not implemented in v0.2\n", strings.Join(rest, " "))
		return 2
	}
}

func printHelp(rest []string, w io.Writer) {
	a, closeFn, err := specembed.OpenDefault()
	if err == nil {
		defer func() { _ = closeFn() }()
	}

	if len(rest) > 0 && a != nil {
		prefix := strings.Join(rest, " ")
		if cs, err := a.GetCLI(prefix); err == nil {
			_, _ = fmt.Fprintf(w, "%s\n\nUsage:\n  %s\n", cs.Summary, cs.Usage)
			if len(cs.Args) > 0 {
				_, _ = fmt.Fprintln(w, "\nArguments:")
				for _, arg := range cs.Args {
					req := ""
					if arg.Required {
						req = " (required)"
					}
					_, _ = fmt.Fprintf(w, "  %-20s %s%s\n", arg.Name, arg.Description, req)
				}
			}
			if len(cs.Flags) > 0 {
				_, _ = fmt.Fprintln(w, "\nFlags:")
				for _, f := range cs.Flags {
					req := ""
					if f.Required {
						req = " (required)"
					}
					_, _ = fmt.Fprintf(w, "  --%-18s %s%s\n", f.Name, f.Description, req)
				}
			}
			return
		}

		// List subcommands matching "<prefix> *.cli.bin"
		matchPrefix := prefix + " "
		var matches []string
		for _, k := range a.Keys() {
			if strings.HasPrefix(k, matchPrefix) && strings.HasSuffix(k, ".cli.bin") {
				matches = append(matches, strings.TrimSuffix(k, ".cli.bin"))
			}
		}
		if len(matches) > 0 {
			_, _ = fmt.Fprintf(w, "Usage:\n  gstratus %s <command> [FLAGS]\n\nAvailable Commands:\n", prefix)
			for _, cmd := range matches {
				summary := ""
				if cs, err := a.GetCLI(cmd); err == nil {
					summary = cs.Summary
				}
				sub := strings.TrimPrefix(cmd, matchPrefix)
				_, _ = fmt.Fprintf(w, "  %-28s %s\n", sub, summary)
			}
			return
		}
	}

	groupDescriptions := map[string]string{
		"auth":     "Resolve credentials and print tokens",
		"compute":  "Manage Compute Engine resources",
		"config":   "Manage gcloud-compatible configuration properties",
		"iam":      "Manage IAM service accounts and roles",
		"projects": "List and describe Google Cloud projects",
		"pubsub":   "Manage Cloud Pub/Sub topics and subscriptions",
		"run":      "Manage Cloud Run v2 services and jobs",
		"secrets":  "Manage Secret Manager secrets and versions",
		"services": "List enabled Google Cloud APIs",
		"storage":  "Manage Cloud Storage buckets and objects",
	}

	var groups []string
	seen := map[string]bool{}
	if a != nil {
		for _, k := range a.Keys() {
			if !strings.HasSuffix(k, ".cli.bin") {
				continue
			}
			cmd := strings.TrimSuffix(k, ".cli.bin")
			top, _, _ := strings.Cut(cmd, " ")
			if top != "" && !seen[top] {
				seen[top] = true
				groups = append(groups, top)
			}
		}
	}

	_, _ = fmt.Fprint(w, "gstratus - fast, clean-room Go CLI for Google Cloud (v0.2)\n\nUsage:\n  gstratus <group> <command> [FLAGS]\n\nAvailable Groups:\n")
	for _, grp := range groups {
		_, _ = fmt.Fprintf(w, "  %-10s %s\n", grp, groupDescriptions[grp])
	}
	_, _ = fmt.Fprint(w, `
Global Flags:
  --project=PROJECT
  --account=ACCOUNT
  --configuration=NAME
  --format=FORMAT        json | yaml | csv | table | value(FIELD,...)
  --filter=EXPR
  --quiet, -q
  --verbosity=LEVEL
  --log-http
  --impersonate-service-account=EMAIL
  --access-token-file=PATH
  --help, -h
`)
}
