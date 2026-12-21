package configcmd

import (
	"fmt"
	"io"

	"github.com/tonymet/gstratus/internal/config"
	"github.com/tonymet/gstratus/internal/output"
)

// Run executes `gstratus config <get|set|list>`.
func Run(args []string, store *config.Store, format, filter string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: gstratus config <get|set|list> [ARGS]")
		return 2
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "get":
		if len(rest) != 1 {
			_, _ = fmt.Fprintln(stderr, "usage: gstratus config get <property>")
			return 2
		}
		sec, key := config.ParseProperty(rest[0])
		val := store.Resolve(sec, key, "")
		if val != "" {
			_, _ = fmt.Fprintln(stdout, val)
		}
		return 0
	case "set":
		if len(rest) != 2 {
			_, _ = fmt.Fprintln(stderr, "usage: gstratus config set <property> <value>")
			return 2
		}
		sec, key := config.ParseProperty(rest[0])
		if err := store.Set(sec, key, rest[1]); err != nil {
			_, _ = fmt.Fprintf(stderr, "gstratus config set: %v\n", err)
			return 1
		}
		_, _ = fmt.Fprintf(stderr, "Updated property [%s/%s].\n", sec, key)
		return 0
	case "list":
		data := any(store.Sections)
		if len(rest) == 1 {
			if sec, ok := store.Sections[rest[0]]; ok {
				data = map[string]any{rest[0]: sec}
			} else {
				data = map[string]any{}
			}
		} else if len(rest) > 1 {
			_, _ = fmt.Fprintln(stderr, "usage: gstratus config list [section]")
			return 2
		}
		if err := output.Write(stdout, data, format, filter, "yaml", nil); err != nil {
			_, _ = fmt.Fprintf(stderr, "gstratus config list: %v\n", err)
			return 1
		}
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "gstratus: command \"config %s\" is not implemented in v0.1\n", sub)
		return 2
	}
}
