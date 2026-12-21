package auth

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultTokenEndpoint = "https://oauth2.googleapis.com/token"
	defaultMetadataBase  = "http://metadata.google.internal"
	defaultIAMBase       = "https://iamcredentials.googleapis.com"
	cloudPlatformScope   = "https://www.googleapis.com/auth/cloud-platform"
)

// Options configures credential resolution across all 5 chain stages.
type Options struct {
	ConfigDir       string
	Account         string
	AccessTokenFile string
	ImpersonateSA   string
	Audiences       string
	HTTPClient      *http.Client
	TokenEndpoint   string
	MetadataBaseURL string
	IAMBaseURL      string
}

// AccountInfo describes an available credential for `auth list`.
type AccountInfo struct {
	Account string `json:"account"`
	Status  string `json:"status"`
	Source  string `json:"source"`
}

type storedCredential struct {
	Account      string `json:"-"`
	Type         string `json:"type"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
	TokenURI     string `json:"token_uri"`
	PrivateKey   string `json:"private_key"`
	ClientEmail  string `json:"client_email"`
}

func (o *Options) httpClient() *http.Client {
	if o.HTTPClient != nil {
		return o.HTTPClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (o *Options) tokenURL() string {
	if o.TokenEndpoint != "" {
		return o.TokenEndpoint
	}
	return defaultTokenEndpoint
}

func (o *Options) metadataURL() string {
	if o.MetadataBaseURL != "" {
		return strings.TrimRight(o.MetadataBaseURL, "/")
	}
	return defaultMetadataBase
}

func (o *Options) iamURL() string {
	if o.IAMBaseURL != "" {
		return strings.TrimRight(o.IAMBaseURL, "/")
	}
	return defaultIAMBase
}

// ResolveAccessToken resolves an OAuth2 access token using the 5-step chain:
// 1. CLOUDSDK_AUTH_ACCESS_TOKEN / --access-token-file
// 2. Service account impersonation (--impersonate-service-account)
// 3. gcloud SQLite stores (credentials.db, access_tokens.db)
// 4. ADC (GOOGLE_APPLICATION_CREDENTIALS, application_default_credentials.json)
// 5. GCE/Cloud Run metadata server
func ResolveAccessToken(ctx context.Context, opts Options) (string, error) {
	// Step 1: Direct token override.
	if tok := strings.TrimSpace(os.Getenv("CLOUDSDK_AUTH_ACCESS_TOKEN")); tok != "" {
		return tok, nil
	}
	if opts.AccessTokenFile != "" {
		b, err := os.ReadFile(opts.AccessTokenFile)
		if err != nil {
			return "", fmt.Errorf("read --access-token-file: %w", err)
		}
		if tok := strings.TrimSpace(string(b)); tok != "" {
			return tok, nil
		}
		return "", errors.New("--access-token-file is empty")
	}

	// Step 2: Service account impersonation wraps underlying source credential.
	if opts.ImpersonateSA != "" {
		baseOpts := opts
		baseOpts.ImpersonateSA = ""
		baseTok, err := resolveBaseAccessToken(ctx, baseOpts)
		if err != nil {
			return "", fmt.Errorf("resolve source credential for impersonation: %w", err)
		}
		return impersonateAccessToken(ctx, opts.httpClient(), opts.iamURL(), baseTok, opts.ImpersonateSA)
	}

	return resolveBaseAccessToken(ctx, opts)
}

func resolveBaseAccessToken(ctx context.Context, opts Options) (string, error) {
	// Step 3: gcloud SQLite stores.
	if opts.ConfigDir != "" {
		if tok, exp, err := readSQLiteAccessToken(ctx, opts.ConfigDir, opts.Account); err == nil && tok != "" {
			if exp.IsZero() || time.Until(exp) > 60*time.Second {
				return tok, nil
			}
		}
		creds, err := readSQLiteCredentials(ctx, opts.ConfigDir, opts.Account)
		if err == nil && len(creds) > 0 {
			tok, err := exchangeCredential(ctx, opts.httpClient(), opts.tokenURL(), creds[0])
			if err == nil {
				return tok, nil
			}
		}
	}

	// Step 4: Application Default Credentials.
	if adcPath := findADCPath(opts.ConfigDir); adcPath != "" {
		b, err := os.ReadFile(adcPath)
		if err == nil {
			var cred storedCredential
			if err := json.Unmarshal(b, &cred); err == nil {
				tok, err := exchangeCredential(ctx, opts.httpClient(), opts.tokenURL(), cred)
				if err == nil {
					return tok, nil
				}
			}
		}
	}

	// Step 5: GCE / Cloud Run metadata server.
	tok, err := fetchMetadataToken(ctx, opts.httpClient(), opts.metadataURL())
	if err == nil && tok != "" {
		return tok, nil
	}

	return "", errors.New("no valid credentials found in token env/file, gcloud SQLite store, ADC, or metadata server")
}

// ResolveIdentityToken returns an OIDC identity token via impersonation or metadata server.
func ResolveIdentityToken(ctx context.Context, opts Options) (string, error) {
	aud := opts.Audiences
	if aud == "" {
		aud = "https://www.googleapis.com"
	}
	if opts.ImpersonateSA != "" {
		baseOpts := opts
		baseOpts.ImpersonateSA = ""
		baseTok, err := resolveBaseAccessToken(ctx, baseOpts)
		if err != nil {
			return "", err
		}
		return impersonateIDToken(ctx, opts.httpClient(), opts.iamURL(), baseTok, opts.ImpersonateSA, aud)
	}
	return fetchMetadataIdentity(ctx, opts.httpClient(), opts.metadataURL(), aud)
}

// ListAccounts enumerates known accounts from SQLite credentials and ADC.
func ListAccounts(ctx context.Context, opts Options) ([]AccountInfo, error) {
	var out []AccountInfo
	if opts.ConfigDir != "" {
		creds, err := readSQLiteCredentials(ctx, opts.ConfigDir, "")
		if err != nil {
			return nil, err
		}
		for _, c := range creds {
			status := ""
			if opts.Account != "" && c.Account == opts.Account {
				status = "ACTIVE"
			}
			out = append(out, AccountInfo{
				Account: c.Account,
				Status:  status,
				Source:  "gcloud-sqlite",
			})
		}
	}
	if len(out) == 0 {
		if adcPath := findADCPath(opts.ConfigDir); adcPath != "" {
			if b, err := os.ReadFile(adcPath); err == nil {
				var c storedCredential
				if json.Unmarshal(b, &c) == nil && c.ClientEmail != "" {
					out = append(out, AccountInfo{
						Account: c.ClientEmail,
						Status:  "ACTIVE",
						Source:  "adc",
					})
				}
			}
		}
	}
	return out, nil
}

func findADCPath(configDir string) string {
	if p := os.Getenv("GOOGLE_APPLICATION_CREDENTIALS"); p != "" {
		return p
	}
	if configDir != "" {
		p := filepath.Join(configDir, "application_default_credentials.json")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func exchangeCredential(ctx context.Context, client *http.Client, defaultURL string, c storedCredential) (string, error) {
	tokenURL := defaultURL
	if c.TokenURI != "" && defaultURL == defaultTokenEndpoint {
		tokenURL = c.TokenURI
	}

	switch {
	case c.Type == "service_account" || (c.PrivateKey != "" && c.ClientEmail != ""):
		assertion, err := signJWTAssertion(c.ClientEmail, c.PrivateKey, tokenURL, cloudPlatformScope)
		if err != nil {
			return "", err
		}
		form := url.Values{
			"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
			"assertion":  {assertion},
		}
		return postTokenForm(ctx, client, tokenURL, form)
	case c.RefreshToken != "":
		form := url.Values{
			"grant_type":    {"refresh_token"},
			"client_id":     {c.ClientID},
			"client_secret": {c.ClientSecret},
			"refresh_token": {c.RefreshToken},
		}
		return postTokenForm(ctx, client, tokenURL, form)
	default:
		return "", errors.New("unsupported credential type")
	}
}

func postTokenForm(ctx context.Context, client *http.Client, tokenURL string, form url.Values) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token endpoint HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var parsed struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	if parsed.AccessToken == "" {
		return "", errors.New("token response missing access_token")
	}
	return parsed.AccessToken, nil
}

func signJWTAssertion(email, pemKey, aud, scope string) (string, error) {
	block, _ := pem.Decode([]byte(pemKey))
	if block == nil {
		return "", errors.New("invalid service account PEM private key")
	}
	var rsaKey *rsa.PrivateKey
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		var ok bool
		rsaKey, ok = k.(*rsa.PrivateKey)
		if !ok {
			return "", errors.New("private key is not RSA")
		}
	} else if k, err2 := x509.ParsePKCS1PrivateKey(block.Bytes); err2 == nil {
		rsaKey = k
	} else {
		return "", fmt.Errorf("parse private key: %w", err)
	}

	now := time.Now().Unix()
	hdrJSON, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claimsJSON, _ := json.Marshal(map[string]any{
		"iss":   email,
		"scope": scope,
		"aud":   aud,
		"iat":   now,
		"exp":   now + 3600,
	})
	unsigned := base64.RawURLEncoding.EncodeToString(hdrJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	sum := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, rsaKey, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func impersonateAccessToken(ctx context.Context, client *http.Client, iamBase, baseToken, sa string) (string, error) {
	endpoint := fmt.Sprintf("%s/v1/projects/-/serviceAccounts/%s:generateAccessToken", iamBase, url.PathEscape(sa))
	payload, _ := json.Marshal(map[string]any{
		"scope": []string{cloudPlatformScope},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+baseToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("impersonate access token HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		AccessToken string `json:"accessToken"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", err
	}
	return out.AccessToken, nil
}

func impersonateIDToken(ctx context.Context, client *http.Client, iamBase, baseToken, sa, aud string) (string, error) {
	endpoint := fmt.Sprintf("%s/v1/projects/-/serviceAccounts/%s:generateIdToken", iamBase, url.PathEscape(sa))
	payload, _ := json.Marshal(map[string]any{
		"audience":     aud,
		"includeEmail": true,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+baseToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("impersonate identity token HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", err
	}
	return out.Token, nil
}

func fetchMetadataToken(ctx context.Context, client *http.Client, base string) (string, error) {
	mCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(mCtx, http.MethodGet, base+"/computeMetadata/v1/instance/service-accounts/default/token", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Metadata-Flavor", "Google")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("metadata HTTP %d", resp.StatusCode)
	}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	return out.AccessToken, nil
}

func fetchMetadataIdentity(ctx context.Context, client *http.Client, base, aud string) (string, error) {
	mCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	u := base + "/computeMetadata/v1/instance/service-accounts/default/identity?audience=" + url.QueryEscape(aud)
	req, err := http.NewRequestWithContext(mCtx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Metadata-Flavor", "Google")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("metadata identity HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return strings.TrimSpace(string(b)), nil
}

func parseExpiry(s string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized expiry %q", s)
}
