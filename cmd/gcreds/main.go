// Command gcreds is a pure-Go (CGO_ENABLED=0) proof-of-concept that lists
// and reads credentials and cached access tokens from gcloud's SQLite stores.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/tonymet/gstratus/internal/sqlite3ro"
)

type credPayload struct {
	Type         string `json:"type"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
	Universe     string `json:"universe_domain"`
}

func defaultConfigDir() string {
	if d := os.Getenv("CLOUDSDK_CONFIG"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "gcloud")
}

func redact(s string) string {
	if s == "" {
		return "-"
	}
	if len(s) <= 8 {
		return "****"
	}
	return s[:4] + "..." + s[len(s)-4:]
}

func main() {
	configDir := flag.String("config-dir", defaultConfigDir(), "gcloud config directory")
	raw := flag.Bool("raw", false, "print unredacted credential JSON and tokens")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: gcreds [flags] [list | read <account> | tables <db-path>]\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	args := flag.Args()
	sub := "list"
	if len(args) > 0 {
		sub = args[0]
	}

	switch sub {
	case "list":
		if err := cmdList(*configDir); err != nil {
			fmt.Fprintf(os.Stderr, "gcreds: %v\n", err)
			os.Exit(1)
		}
	case "read", "show":
		acct := ""
		if len(args) > 1 {
			acct = args[1]
		}
		if err := cmdRead(*configDir, acct, *raw); err != nil {
			fmt.Fprintf(os.Stderr, "gcreds: %v\n", err)
			os.Exit(1)
		}
	case "tables":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "gcreds: tables requires <db-path>")
			os.Exit(2)
		}
		if err := cmdTables(args[1]); err != nil {
			fmt.Fprintf(os.Stderr, "gcreds: %v\n", err)
			os.Exit(1)
		}
	default:
		flag.Usage()
		os.Exit(2)
	}
}

func cmdList(configDir string) error {
	credDBPath := filepath.Join(configDir, "credentials.db")
	db, err := sqlite3ro.Open(credDBPath)
	if err != nil {
		return fmt.Errorf("open %s: %w", credDBPath, err)
	}
	defer func() { _ = db.Close() }()

	credRows, err := db.ScanTable("credentials")
	if err != nil {
		return err
	}

	expiries := map[string]string{}
	tokDBPath := filepath.Join(configDir, "access_tokens.db")
	if tdb, err := sqlite3ro.Open(tokDBPath); err == nil {
		if trows, err := tdb.ScanTable("access_tokens"); err == nil {
			for _, r := range trows {
				if len(r) >= 3 {
					expiries[r[0].String()] = r[2].String()
				}
			}
		}
		_ = tdb.Close()
	}

	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ACCOUNT\tTYPE\tCLIENT_ID\tTOKEN_EXPIRY")
	for _, r := range credRows {
		if len(r) < 2 {
			continue
		}
		acct := r[0].String()
		var p credPayload
		_ = json.Unmarshal([]byte(r[1].String()), &p)
		cid := p.ClientID
		if cid == "" {
			cid = "-"
		}
		exp := expiries[acct]
		if exp == "" {
			exp = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", acct, p.Type, cid, exp)
	}
	return tw.Flush()
}

func cmdRead(configDir, account string, raw bool) error {
	credDBPath := filepath.Join(configDir, "credentials.db")
	db, err := sqlite3ro.Open(credDBPath)
	if err != nil {
		return fmt.Errorf("open %s: %w", credDBPath, err)
	}
	defer func() { _ = db.Close() }()

	credRows, err := db.ScanTable("credentials")
	if err != nil {
		return err
	}

	tokens := map[string][2]string{}
	tokDBPath := filepath.Join(configDir, "access_tokens.db")
	if tdb, err := sqlite3ro.Open(tokDBPath); err == nil {
		if trows, err := tdb.ScanTable("access_tokens"); err == nil {
			for _, r := range trows {
				if len(r) >= 3 {
					tokens[r[0].String()] = [2]string{r[1].String(), r[2].String()}
				}
			}
		}
		_ = tdb.Close()
	}

	matched := 0
	for _, r := range credRows {
		if len(r) < 2 {
			continue
		}
		acct := r[0].String()
		if account != "" && !strings.EqualFold(acct, account) {
			continue
		}
		matched++
		if raw {
			fmt.Printf("=== %s ===\n%s\n", acct, r[1].String())
			if tok, ok := tokens[acct]; ok {
				fmt.Printf("access_token: %s\ntoken_expiry: %s\n", tok[0], tok[1])
			}
			continue
		}
		var p credPayload
		_ = json.Unmarshal([]byte(r[1].String()), &p)
		fmt.Printf("Account:       %s\n", acct)
		fmt.Printf("Type:          %s\n", p.Type)
		fmt.Printf("Client ID:     %s\n", p.ClientID)
		fmt.Printf("Refresh Token: %s\n", redact(p.RefreshToken))
		if tok, ok := tokens[acct]; ok {
			fmt.Printf("Access Token:  %s\n", redact(tok[0]))
			fmt.Printf("Token Expiry:  %s\n", tok[1])
		}
		fmt.Println()
	}
	if matched == 0 {
		return fmt.Errorf("no matching credentials found")
	}
	return nil
}

func cmdTables(dbPath string) error {
	db, err := sqlite3ro.Open(dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	tables, err := db.Tables()
	if err != nil {
		return err
	}
	for _, t := range tables {
		fmt.Printf("%s (rootpage=%d): %s\n", t.Name, t.RootPage, t.SQL)
	}
	return nil
}
