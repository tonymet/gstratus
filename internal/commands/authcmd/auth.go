package authcmd

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/tonymet/gstratus/internal/auth"
	"github.com/tonymet/gstratus/internal/output"
)

// Run executes `gstratus auth <print-access-token|print-identity-token|list>`.
func Run(ctx context.Context, args []string, opts auth.Options, format, filter string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: gstratus auth <print-access-token|print-identity-token|list>")
		return 2
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "print-access-token":
		if len(rest) > 0 {
			_, _ = fmt.Fprintf(stderr, "gstratus auth print-access-token: unexpected argument %q\n", rest[0])
			return 2
		}
		tok, err := auth.ResolveAccessToken(ctx, opts)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "gstratus auth print-access-token: %v\n", err)
			return 1
		}
		_, _ = fmt.Fprintln(stdout, tok)
		return 0

	case "print-identity-token":
		for i := 0; i < len(rest); i++ {
			a := rest[i]
			if strings.HasPrefix(a, "--audiences=") {
				opts.Audiences = strings.TrimPrefix(a, "--audiences=")
			} else if a == "--audiences" && i+1 < len(rest) {
				i++
				opts.Audiences = rest[i]
			} else {
				_, _ = fmt.Fprintf(stderr, "gstratus auth print-identity-token: unknown flag or arg %q\n", a)
				return 2
			}
		}
		tok, err := auth.ResolveIdentityToken(ctx, opts)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "gstratus auth print-identity-token: %v\n", err)
			return 1
		}
		_, _ = fmt.Fprintln(stdout, tok)
		return 0

	case "list":
		if len(rest) > 0 {
			_, _ = fmt.Fprintf(stderr, "gstratus auth list: unexpected argument %q\n", rest[0])
			return 2
		}
		accts, err := auth.ListAccounts(ctx, opts)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "gstratus auth list: %v\n", err)
			return 1
		}
		if err := output.Write(stdout, accts, format, filter, "table", []string{"status", "account", "source"}); err != nil {
			_, _ = fmt.Fprintf(stderr, "gstratus auth list: %v\n", err)
			return 1
		}
		return 0

	default:
		_, _ = fmt.Fprintf(stderr, "gstratus: command \"auth %s\" is not implemented in v0.1\n", sub)
		return 2
	}
}
