package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestResolveAccessTokenChain(t *testing.T) {
	ctx := context.Background()

	// 1. Env var wins.
	t.Setenv("CLOUDSDK_AUTH_ACCESS_TOKEN", "env-tok-1")
	tok, err := ResolveAccessToken(ctx, Options{})
	if err != nil || tok != "env-tok-1" {
		t.Fatalf("expected env-tok-1, got %q (%v)", tok, err)
	}
	t.Setenv("CLOUDSDK_AUTH_ACCESS_TOKEN", "")

	// 1b. --access-token-file.
	tokFile := filepath.Join(t.TempDir(), "tok")
	if err := os.WriteFile(tokFile, []byte("file-tok-2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tok, err = ResolveAccessToken(ctx, Options{AccessTokenFile: tokFile})
	if err != nil || tok != "file-tok-2" {
		t.Fatalf("expected file-tok-2, got %q (%v)", tok, err)
	}

	// 3. SQLite access_tokens.db + credentials.db.
	cfgDir := t.TempDir()
	setupMockSQLite(t, cfgDir, "alice@example.com", "cached-sqlite-tok", time.Now().Add(10*time.Minute))
	tok, err = ResolveAccessToken(ctx, Options{ConfigDir: cfgDir, Account: "alice@example.com"})
	if err != nil || tok != "cached-sqlite-tok" {
		t.Fatalf("expected cached-sqlite-tok, got %q (%v)", tok, err)
	}

	// 2. Impersonation wrapping SQLite source credential.
	iamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cached-sqlite-tok" {
			http.Error(w, "bad auth", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"accessToken": "imp-tok-3"})
	}))
	defer iamSrv.Close()
	tok, err = ResolveAccessToken(ctx, Options{
		ConfigDir:     cfgDir,
		Account:       "alice@example.com",
		ImpersonateSA: "sa@proj.iam.gserviceaccount.com",
		IAMBaseURL:    iamSrv.URL,
	})
	if err != nil || tok != "imp-tok-3" {
		t.Fatalf("expected imp-tok-3, got %q (%v)", tok, err)
	}

	// 4. ADC service_account JWT assertion.
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der := x509.MarshalPKCS1PrivateKey(key)
	pemStr := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: der}))
	adcFile := filepath.Join(t.TempDir(), "adc.json")
	adcBytes, _ := json.Marshal(map[string]string{
		"type":         "service_account",
		"client_email": "bot@proj.iam.gserviceaccount.com",
		"private_key":  pemStr,
	})
	if err := os.WriteFile(adcFile, adcBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", adcFile)

	tokSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "adc-jwt-tok"})
	}))
	defer tokSrv.Close()
	tok, err = ResolveAccessToken(ctx, Options{TokenEndpoint: tokSrv.URL})
	if err != nil || tok != "adc-jwt-tok" {
		t.Fatalf("expected adc-jwt-tok, got %q (%v)", tok, err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "")

	// 5. Metadata server fallback.
	metaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Metadata-Flavor") != "Google" {
			http.Error(w, "missing header", http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "meta-tok-5"})
	}))
	defer metaSrv.Close()
	tok, err = ResolveAccessToken(ctx, Options{MetadataBaseURL: metaSrv.URL})
	if err != nil || tok != "meta-tok-5" {
		t.Fatalf("expected meta-tok-5, got %q (%v)", tok, err)
	}
}

func setupMockSQLite(t *testing.T, dir, account, accessToken string, expiry time.Time) {
	t.Helper()
	writeMinimalSQLiteDB(t, filepath.Join(dir, "credentials.db"), "credentials",
		"CREATE TABLE credentials (account_id TEXT PRIMARY KEY, value TEXT)",
		[][]string{{account, `{"type":"authorized_user","refresh_token":"rt"}`}},
	)
	writeMinimalSQLiteDB(t, filepath.Join(dir, "access_tokens.db"), "access_tokens",
		"CREATE TABLE access_tokens (account_id TEXT PRIMARY KEY, access_token TEXT, token_expiry TEXT)",
		[][]string{{account, accessToken, expiry.UTC().Format(time.RFC3339)}},
	)
}

func writeMinimalSQLiteDB(t *testing.T, path, tableName, createSQL string, rows [][]string) {
	t.Helper()
	const pageSize = 4096
	buf := make([]byte, 2*pageSize)

	// 100-byte SQLite header on Page 1.
	copy(buf[0:16], "SQLite format 3\x00")
	binary.BigEndian.PutUint16(buf[16:18], pageSize)
	buf[18], buf[19] = 1, 1
	buf[21], buf[22], buf[23] = 64, 32, 32
	binary.BigEndian.PutUint32(buf[28:32], 2)

	// Page 1: sqlite_schema pointing tableName -> rootpage 2.
	schemaRec := encodeTestRecord(
		testText("table"), testText(tableName), testText(tableName), testInt(2), testText(createSQL),
	)
	writeLeafPage(buf[0:pageSize], 100, [][]byte{encodeLeafCell(1, schemaRec)})

	// Page 2: data rows.
	var cells [][]byte
	for i, r := range rows {
		vals := make([][]byte, len(r))
		for j, s := range r {
			vals[j] = testText(s)
		}
		cells = append(cells, encodeLeafCell(uint64(i+1), encodeTestRecord(vals...)))
	}
	writeLeafPage(buf[pageSize:2*pageSize], 0, cells)

	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeLeafPage(page []byte, hdrOff int, cells [][]byte) {
	page[hdrOff] = 0x0d
	binary.BigEndian.PutUint16(page[hdrOff+3:hdrOff+5], uint16(len(cells)))
	pos := len(page)
	for i, c := range cells {
		pos -= len(c)
		copy(page[pos:pos+len(c)], c)
		binary.BigEndian.PutUint16(page[hdrOff+8+i*2:hdrOff+10+i*2], uint16(pos))
	}
	binary.BigEndian.PutUint16(page[hdrOff+5:hdrOff+7], uint16(pos))
}

func encodeLeafCell(rowid uint64, payload []byte) []byte {
	var out []byte
	out = appendTestVarint(out, uint64(len(payload)))
	out = appendTestVarint(out, rowid)
	return append(out, payload...)
}

type testCol struct {
	serial uint64
	data   []byte
}

func testText(s string) []byte {
	b := []byte(s)
	var out []byte
	out = appendTestVarint(out, uint64(len(b)*2+13))
	return append(out, b...)
}

func testInt(v byte) []byte {
	// Encode as 1-byte signed int (serial type 1).
	return []byte{1, v}
}

func encodeTestRecord(encodedCols ...[]byte) []byte {
	// Each encodedCol has [varint serialType][data...] except testInt which is [1, v].
	var hdr, body []byte
	for _, c := range encodedCols {
		// Read serial type length (1 byte for small strings/ints).
		if c[0] == 1 && len(c) == 2 {
			hdr = append(hdr, 1)
			body = append(body, c[1])
			continue
		}
		// Find varint end in c.
		vi := 0
		for vi < len(c) && c[vi]&0x80 != 0 {
			vi++
		}
		vi++
		hdr = append(hdr, c[:vi]...)
		body = append(body, c[vi:]...)
	}
	hdrLen := 1 + len(hdr)
	if hdrLen >= 128 {
		hdrLen++
	}
	var out []byte
	out = appendTestVarint(out, uint64(hdrLen))
	out = append(out, hdr...)
	return append(out, body...)
}

func appendTestVarint(dst []byte, v uint64) []byte {
	var tmp [9]byte
	n := 0
	for {
		tmp[n] = byte(v & 0x7f)
		v >>= 7
		n++
		if v == 0 {
			break
		}
	}
	for i := n - 1; i >= 0; i-- {
		b := tmp[i]
		if i > 0 {
			b |= 0x80
		}
		dst = append(dst, b)
	}
	return dst
}
