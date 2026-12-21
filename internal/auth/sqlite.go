package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/tonymet/gstratus/internal/sqlite3ro"
)

func readSQLiteCredentials(ctx context.Context, configDir, account string) ([]storedCredential, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dbPath := filepath.Join(configDir, "credentials.db")
	db, err := sqlite3ro.Open(dbPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("open credentials.db: %w", err)
	}
	defer func() { _ = db.Close() }()

	rows, err := db.ScanTable("credentials")
	if err != nil {
		return nil, fmt.Errorf("query credentials.db: %w", err)
	}

	var out []storedCredential
	for _, r := range rows {
		if len(r) < 2 {
			continue
		}
		acct := r[0].String()
		if account != "" && acct != account {
			continue
		}
		var c storedCredential
		if err := json.Unmarshal([]byte(r[1].String()), &c); err != nil {
			continue
		}
		c.Account = acct
		out = append(out, c)
	}
	return out, nil
}

func readSQLiteAccessToken(ctx context.Context, configDir, account string) (string, time.Time, error) {
	if account == "" {
		return "", time.Time{}, nil
	}
	if err := ctx.Err(); err != nil {
		return "", time.Time{}, err
	}
	dbPath := filepath.Join(configDir, "access_tokens.db")
	db, err := sqlite3ro.Open(dbPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", time.Time{}, nil
		}
		return "", time.Time{}, fmt.Errorf("open access_tokens.db: %w", err)
	}
	defer func() { _ = db.Close() }()

	rows, err := db.ScanTable("access_tokens")
	if err != nil {
		return "", time.Time{}, nil
	}
	for _, r := range rows {
		if len(r) < 3 {
			continue
		}
		if r[0].String() != account {
			continue
		}
		exp, err := parseExpiry(r[2].String())
		if err != nil {
			return "", time.Time{}, nil
		}
		return r[1].String(), exp, nil
	}
	return "", time.Time{}, nil
}
