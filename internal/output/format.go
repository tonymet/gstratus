package output

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"
)

// Column defines a display column with optional header override and transform.
type Column struct {
	Header    string
	Field     string
	Transform string // "", "basename"
}

// Write filters and formats data to w using the requested format (or defaultFormat).
func Write(w io.Writer, data any, formatStr, filterStr, defaultFormat string, defaultCols []string) error {
	cols := make([]Column, len(defaultCols))
	for i, c := range defaultCols {
		cols[i] = Column{Field: c}
	}
	return WriteColumns(w, data, formatStr, filterStr, defaultFormat, cols)
}

// WriteColumns filters and formats data using explicit Column definitions.
func WriteColumns(w io.Writer, data any, formatStr, filterStr, defaultFormat string, defaultCols []Column) error {
	if formatStr == "" {
		formatStr = defaultFormat
	}
	if formatStr == "" {
		formatStr = "json"
	}

	pred, err := ParseFilter(filterStr)
	if err != nil {
		return err
	}

	norm, isSlice, err := normalize(data)
	if err != nil {
		return err
	}

	var items []map[string]any
	if isSlice {
		rawSlice := norm.([]map[string]any)
		items = make([]map[string]any, 0, len(rawSlice))
		for _, item := range rawSlice {
			if pred(item) {
				items = append(items, item)
			}
		}
	} else if m, ok := norm.(map[string]any); ok {
		if pred(m) {
			items = []map[string]any{m}
		}
	}

	kind, specCols := parseFormatSpec(formatStr)
	cols := defaultCols
	if len(specCols) > 0 {
		cols = make([]Column, len(specCols))
		for i, c := range specCols {
			cols[i] = Column{Field: c}
		}
	}

	switch kind {
	case "json":
		var out any = items
		if !isSlice {
			if len(items) == 0 {
				return nil
			}
			out = items[0]
		}
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	case "yaml":
		var out any = items
		if !isSlice {
			if len(items) == 0 {
				return nil
			}
			out = items[0]
		}
		return writeYAML(w, out, 0)
	case "csv":
		return writeCSV(w, items, cols)
	case "table":
		return writeTable(w, items, cols)
	case "value":
		return writeValue(w, items, cols)
	default:
		return fmt.Errorf("unsupported --format %q (supported: json, yaml, csv, table, value(...))", formatStr)
	}
}

func parseFormatSpec(s string) (kind string, cols []string) {
	s = strings.TrimSpace(s)
	if idx := strings.IndexByte(s, '('); idx > 0 && strings.HasSuffix(s, ")") {
		kind = strings.ToLower(strings.TrimSpace(s[:idx]))
		inner := s[idx+1 : len(s)-1]
		for _, part := range strings.Split(inner, ",") {
			if c := strings.TrimSpace(part); c != "" {
				cols = append(cols, c)
			}
		}
		return kind, cols
	}
	return strings.ToLower(s), nil
}

func normalize(data any) (any, bool, error) {
	b, err := json.Marshal(data)
	if err != nil {
		return nil, false, err
	}
	trimmed := strings.TrimSpace(string(b))
	if strings.HasPrefix(trimmed, "[") {
		var slice []map[string]any
		if err := json.Unmarshal(b, &slice); err != nil {
			return nil, false, err
		}
		return slice, true, nil
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, false, err
	}
	return m, false, nil
}

func inferColumns(items []map[string]any, cols []Column) []Column {
	if len(cols) > 0 {
		return cols
	}
	seen := make(map[string]struct{})
	for _, it := range items {
		for k := range it {
			seen[k] = struct{}{}
		}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Column, len(keys))
	for i, k := range keys {
		out[i] = Column{Field: k}
	}
	return out
}

func formatCell(item map[string]any, col Column) string {
	v, ok := LookupPath(item, col.Field)
	if !ok || v == nil {
		return ""
	}
	var s string
	switch t := v.(type) {
	case string:
		s = t
	case float64, bool, int, int64:
		s = fmt.Sprint(t)
	default:
		b, _ := json.Marshal(t)
		s = string(b)
	}
	if col.Transform == "basename" {
		if idx := strings.LastIndexByte(s, '/'); idx >= 0 {
			return s[idx+1:]
		}
	}
	return s
}

func writeTable(w io.Writer, items []map[string]any, cols []Column) error {
	if len(items) == 0 {
		return nil
	}
	cols = inferColumns(items, cols)
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	headers := make([]string, len(cols))
	for i, c := range cols {
		if c.Header != "" {
			headers[i] = c.Header
		} else {
			headers[i] = strings.ToUpper(strings.ReplaceAll(c.Field, ".", "_"))
		}
	}
	_, _ = fmt.Fprintln(tw, strings.Join(headers, "\t"))
	row := make([]string, len(cols))
	for _, it := range items {
		for i, c := range cols {
			row[i] = formatCell(it, c)
		}
		_, _ = fmt.Fprintln(tw, strings.Join(row, "\t"))
	}
	return tw.Flush()
}

func writeCSV(w io.Writer, items []map[string]any, cols []Column) error {
	if len(items) == 0 {
		return nil
	}
	cols = inferColumns(items, cols)
	cw := csv.NewWriter(w)
	headers := make([]string, len(cols))
	for i, c := range cols {
		if c.Header != "" {
			headers[i] = c.Header
		} else {
			headers[i] = c.Field
		}
	}
	if err := cw.Write(headers); err != nil {
		return err
	}
	row := make([]string, len(cols))
	for _, it := range items {
		for i, c := range cols {
			row[i] = formatCell(it, c)
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func writeValue(w io.Writer, items []map[string]any, cols []Column) error {
	if len(cols) == 0 {
		return fmt.Errorf("value(...) format requires at least one field")
	}
	vals := make([]string, len(cols))
	for _, it := range items {
		for i, c := range cols {
			vals[i] = formatCell(it, c)
		}
		if _, err := fmt.Fprintln(w, strings.Join(vals, "\t")); err != nil {
			return err
		}
	}
	return nil
}

func writeYAML(w io.Writer, v any, indent int) error {
	pad := strings.Repeat("  ", indent)
	switch val := v.(type) {
	case []map[string]any:
		if len(val) == 0 {
			_, err := fmt.Fprintln(w, "[]")
			return err
		}
		for _, item := range val {
			if _, err := fmt.Fprintf(w, "%s- ", pad); err != nil {
				return err
			}
			if err := writeYAMLMapInlineFirst(w, item, indent+1); err != nil {
				return err
			}
		}
		return nil
	case []any:
		if len(val) == 0 {
			_, err := fmt.Fprintln(w, "[]")
			return err
		}
		for _, item := range val {
			if _, err := fmt.Fprintf(w, "%s- ", pad); err != nil {
				return err
			}
			if err := writeYAML(w, item, indent+1); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		if len(val) == 0 {
			_, err := fmt.Fprintln(w, "{}")
			return err
		}
		keys := sortedMapKeys(val)
		for _, k := range keys {
			sub := val[k]
			switch sub.(type) {
			case map[string]any, []any, []map[string]any:
				if _, err := fmt.Fprintf(w, "%s%s:\n", pad, k); err != nil {
					return err
				}
				if err := writeYAML(w, sub, indent+1); err != nil {
					return err
				}
			default:
				if _, err := fmt.Fprintf(w, "%s%s: %s\n", pad, k, yamlScalar(sub)); err != nil {
					return err
				}
			}
		}
		return nil
	default:
		_, err := fmt.Fprintln(w, yamlScalar(val))
		return err
	}
}

func writeYAMLMapInlineFirst(w io.Writer, m map[string]any, indent int) error {
	if len(m) == 0 {
		_, err := fmt.Fprintln(w, "{}")
		return err
	}
	keys := sortedMapKeys(m)
	pad := strings.Repeat("  ", indent)
	for i, k := range keys {
		prefix := pad
		if i == 0 {
			prefix = ""
		}
		sub := m[k]
		switch sub.(type) {
		case map[string]any, []any, []map[string]any:
			if _, err := fmt.Fprintf(w, "%s%s:\n", prefix, k); err != nil {
				return err
			}
			if err := writeYAML(w, sub, indent+1); err != nil {
				return err
			}
		default:
			if _, err := fmt.Fprintf(w, "%s%s: %s\n", prefix, k, yamlScalar(sub)); err != nil {
				return err
			}
		}
	}
	return nil
}

func sortedMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func yamlScalar(v any) string {
	if v == nil {
		return "null"
	}
	switch t := v.(type) {
	case string:
		if t == "" || strings.ContainsAny(t, ":#{}[]&*!|>'\"%@`\n") || strings.TrimSpace(t) != t {
			b, _ := json.Marshal(t)
			return string(b)
		}
		return t
	default:
		return fmt.Sprint(t)
	}
}
