package cli

import (
	"fmt"
	"strings"
)

// UsageError indicates invalid CLI usage or an unimplemented command (exit code 2).
type UsageError struct {
	Msg string
}

func (e *UsageError) Error() string { return e.Msg }

// GlobalFlags holds gcloud-compatible global flags.
type GlobalFlags struct {
	Project         string
	Account         string
	Configuration   string
	Quiet           bool
	Verbosity       string
	Format          string
	Filter          string
	LogHTTP         bool
	ImpersonateSA   string
	AccessTokenFile string
	Help            bool
}

var globalValueFlags = map[string]bool{
	"project":                     true,
	"account":                     true,
	"configuration":               true,
	"verbosity":                   true,
	"format":                      true,
	"filter":                      true,
	"impersonate-service-account": true,
	"access-token-file":           true,
}

var globalBoolFlags = map[string]bool{
	"quiet":    true,
	"log-http": true,
	"help":     true,
}

// ParseArgs extracts global flags anywhere in args and returns remaining
// positional args and command-specific flags.
func ParseArgs(args []string) (GlobalFlags, []string, error) {
	var g GlobalFlags
	var rest []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			rest = append(rest, args[i+1:]...)
			break
		}
		if arg == "-h" {
			g.Help = true
			continue
		}
		if arg == "-q" {
			g.Quiet = true
			continue
		}
		if !strings.HasPrefix(arg, "--") {
			rest = append(rest, arg)
			continue
		}

		name := arg[2:]
		val := ""
		hasEq := false
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			val = name[eq+1:]
			name = name[:eq]
			hasEq = true
		}

		if strings.HasPrefix(name, "no-") {
			base := name[3:]
			if globalBoolFlags[base] {
				setBoolFlag(&g, base, false)
				continue
			}
		}

		if globalBoolFlags[name] {
			if hasEq {
				setBoolFlag(&g, name, val != "false" && val != "0")
			} else {
				setBoolFlag(&g, name, true)
			}
			continue
		}

		if globalValueFlags[name] {
			if !hasEq {
				if i+1 >= len(args) {
					return g, nil, &UsageError{Msg: fmt.Sprintf("flag --%s requires a value", name)}
				}
				i++
				val = args[i]
			}
			setValueFlag(&g, name, val)
			continue
		}

		// Pass command-specific flags through to the subcommand parser.
		rest = append(rest, arg)
	}

	return g, rest, nil
}

func setBoolFlag(g *GlobalFlags, name string, v bool) {
	switch name {
	case "quiet":
		g.Quiet = v
	case "log-http":
		g.LogHTTP = v
	case "help":
		g.Help = v
	}
}

func setValueFlag(g *GlobalFlags, name, v string) {
	switch name {
	case "project":
		g.Project = v
	case "account":
		g.Account = v
	case "configuration":
		g.Configuration = v
	case "verbosity":
		g.Verbosity = v
	case "format":
		g.Format = v
	case "filter":
		g.Filter = v
	case "impersonate-service-account":
		g.ImpersonateSA = v
	case "access-token-file":
		g.AccessTokenFile = v
	}
}
