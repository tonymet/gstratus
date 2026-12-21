package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const DefaultUserAgent = "gstratus/0.1"

// APIError represents a non-2xx HTTP response from a Google Cloud API.
type APIError struct {
	StatusCode int
	Body       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("API error (HTTP %d): %s", e.StatusCode, strings.TrimSpace(e.Body))
}

// Client handles authenticated HTTP requests, scrubbed --log-http output,
// 429/503 retries, and LRO polling.
type Client struct {
	HTTP         *http.Client
	TokenFunc    func(ctx context.Context) (string, error)
	QuotaProject string
	UserAgent    string
	LogWriter    io.Writer
	MaxRetries   int
	BaseBackoff  time.Duration
}

// DoJSON sends an HTTP request with optional JSON body and decodes the JSON response into out.
func (c *Client) DoJSON(ctx context.Context, method, url string, reqBody any, out any) error {
	var bodyBytes []byte
	if reqBody != nil {
		var err error
		bodyBytes, err = json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
	}

	raw, err := c.DoRaw(ctx, method, url, bodyBytes, "application/json")
	if err != nil {
		return err
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

// DoRaw executes an HTTP request with retry handling for 429 and 503.
func (c *Client) DoRaw(ctx context.Context, method, url string, bodyBytes []byte, contentType string) ([]byte, error) {
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	ua := c.UserAgent
	if ua == "" {
		ua = DefaultUserAgent
	}
	maxRetries := c.MaxRetries
	if maxRetries <= 0 {
		maxRetries = 3
	}
	baseBackoff := c.BaseBackoff
	if baseBackoff <= 0 {
		baseBackoff = 200 * time.Millisecond
	}

	var token string
	if c.TokenFunc != nil {
		var err error
		token, err = c.TokenFunc(ctx)
		if err != nil {
			return nil, err
		}
	}

	for attempt := 0; attempt <= maxRetries; attempt++ {
		var bodyReader io.Reader
		if bodyBytes != nil {
			bodyReader = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", ua)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if c.QuotaProject != "" {
			req.Header.Set("X-Goog-User-Project", c.QuotaProject)
		}
		if contentType != "" && bodyBytes != nil {
			req.Header.Set("Content-Type", contentType)
		}

		if c.LogWriter != nil {
			logRequest(c.LogWriter, req, bodyBytes)
		}

		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		respBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		_ = resp.Body.Close()

		if c.LogWriter != nil {
			logResponse(c.LogWriter, resp, respBytes)
		}
		if readErr != nil {
			return nil, fmt.Errorf("read response body: %w", readErr)
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return respBytes, nil
		}

		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable) && attempt < maxRetries {
			wait := retryDelay(resp.Header.Get("Retry-After"), baseBackoff<<attempt)
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
			continue
		}

		return nil, &APIError{StatusCode: resp.StatusCode, Body: string(respBytes)}
	}
	return nil, fmt.Errorf("exhausted retries for %s %s", method, url)
}

// DoStream executes an authenticated HTTP request and returns the response body stream for 2xx responses.
func (c *Client) DoStream(ctx context.Context, method, url string, body io.Reader, contentType string) (io.ReadCloser, error) {
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Minute}
	}
	ua := c.UserAgent
	if ua == "" {
		ua = DefaultUserAgent
	}
	var token string
	if c.TokenFunc != nil {
		var err error
		token, err = c.TokenFunc(ctx)
		if err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", ua)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if c.QuotaProject != "" {
		req.Header.Set("X-Goog-User-Project", c.QuotaProject)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.LogWriter != nil {
		logRequest(c.LogWriter, req, nil)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if c.LogWriter != nil {
		logResponse(c.LogWriter, resp, nil)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		return nil, &APIError{StatusCode: resp.StatusCode, Body: string(b)}
	}
	return resp.Body, nil
}

// PollOperation polls an LRO endpoint until done=true or ctx is cancelled.
func (c *Client) PollOperation(ctx context.Context, opURL string, interval time.Duration) (map[string]any, error) {
	if interval <= 0 {
		interval = 500 * time.Millisecond
	}
	for {
		var op map[string]any
		if err := c.DoJSON(ctx, http.MethodGet, opURL, nil, &op); err != nil {
			return nil, err
		}
		if done, _ := op["done"].(bool); done {
			if errObj, ok := op["error"]; ok && errObj != nil {
				b, _ := json.Marshal(errObj)
				return nil, fmt.Errorf("operation failed: %s", string(b))
			}
			return op, nil
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func retryDelay(retryAfter string, fallback time.Duration) time.Duration {
	if retryAfter != "" {
		if secs, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && secs >= 0 {
			return time.Duration(secs) * time.Second
		}
	}
	return fallback
}

func logRequest(w io.Writer, req *http.Request, body []byte) {
	_, _ = fmt.Fprintf(w, "=======================\n-- request --\n%s %s\n", req.Method, req.URL.String())
	for k, vals := range req.Header {
		val := strings.Join(vals, ", ")
		if strings.EqualFold(k, "Authorization") || strings.EqualFold(k, "X-Goog-Iam-Authority-Selector") {
			val = "[REDACTED]"
		}
		_, _ = fmt.Fprintf(w, "%s: %s\n", k, val)
	}
	if len(body) > 0 {
		_, _ = fmt.Fprintf(w, "\n%s\n", string(body))
	}
}

func logResponse(w io.Writer, resp *http.Response, body []byte) {
	_, _ = fmt.Fprintf(w, "-- response --\n%s\n", resp.Status)
	for k, vals := range resp.Header {
		_, _ = fmt.Fprintf(w, "%s: %s\n", k, strings.Join(vals, ", "))
	}
	if len(body) > 0 {
		_, _ = fmt.Fprintf(w, "\n%s\n", string(body))
	}
}
