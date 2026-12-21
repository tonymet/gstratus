package spec

// ArgSpec describes a positional CLI argument.
type ArgSpec struct {
	Name        string
	Description string
	Required    bool
}

// FlagSpec describes a command-specific CLI flag.
type FlagSpec struct {
	Name        string
	Alias       string
	Type        string // "string", "bool", "int"
	Default     string
	Description string
	Negatable   bool
	Required    bool
}

// ColumnSpec defines a table column header, JSON dot-path, and optional value transform.
type ColumnSpec struct {
	Header    string // e.g. "MACHINE_TYPE", "ROUTING_MODE"
	Field     string // JSON dot-path, e.g. "routingConfig.routingMode"
	Transform string // "", "basename" (last '/' segment of a URL)
}

// CLISpec stores UX metadata for a single CLI command (*.cli.bin).
type CLISpec struct {
	Command     string
	Summary     string
	Usage       string
	Args        []ArgSpec
	Flags       []FlagSpec
	APIMethodID string
	ResponseKey string       // e.g. "items", "aggregated:disks", or "" for single resource
	Columns     []ColumnSpec // default table column definitions
}

// ParamSpec describes a REST Discovery parameter.
type ParamSpec struct {
	Name     string
	Location string // "path" or "query"
	Type     string
	Required bool
}

// APISpec stores pruned REST Discovery metadata for an API method (*.api.gob).
type APISpec struct {
	ID         string
	Service    string
	Version    string
	BaseURL    string
	HTTPMethod string
	Path       string
	Parameters map[string]ParamSpec
	Scopes     []string
}
