// Package client talks to the Euronodes API, a PostgREST service.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DefaultEndpoint is the public API.
const DefaultEndpoint = "https://api.euronodes.com"

// Client is safe for concurrent use.
type Client struct {
	PollInterval time.Duration
	// CreateMu serializes VM orders: the account allows one at a time.
	CreateMu sync.Mutex
	// Unlisted holds names of orders that may exist but are not listed. CreateMu guards it.
	Unlisted map[string]bool

	endpoint  string
	apiKey    string
	userAgent string
	http      *http.Client
}

// New returns a client. An empty endpoint means DefaultEndpoint.
func New(endpoint, apiKey, userAgent string) *Client {
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	return &Client{
		PollInterval: 5 * time.Second,
		Unlisted:     map[string]bool{},
		endpoint:     strings.TrimRight(endpoint, "/"),
		apiKey:       apiKey,
		userAgent:    userAgent,
		http:         &http.Client{Timeout: time.Minute},
	}
}

// APIError is an answer with a status of 300 or higher.
type APIError struct {
	Status  int    `json:"-"`
	Message string `json:"message"`
	Details string `json:"details"`
	Hint    string `json:"hint"`
}

func (e *APIError) Error() string {
	msg := fmt.Sprintf("euronodes API: %d %s: %s", e.Status, http.StatusText(e.Status), e.Message)
	if e.Details != "" {
		msg += " (" + e.Details + ")"
	}
	if e.Hint != "" {
		msg += " Hint: " + e.Hint
	}
	return msg
}

// Eq builds a PostgREST equality filter.
func Eq(v any) string { return fmt.Sprintf("eq.%v", v) }

// Get reads a table such as MyVMs.
func (c *Client) Get(ctx context.Context, name string, q url.Values, out any) error {
	path := "/" + name
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return c.do(ctx, http.MethodGet, path, nil, out)
}

// RPC calls /rpc/<name>. It never retries, because some calls cost money.
func (c *Client) RPC(ctx context.Context, name string, args, out any) error {
	if args == nil {
		args = map[string]any{}
	}
	body, err := json.Marshal(args)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPost, "/rpc/"+name, body, out)
}

func (c *Client) do(ctx context.Context, method, path string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		apiErr := &APIError{Status: resp.StatusCode}
		if json.Unmarshal(data, apiErr) != nil || apiErr.Message == "" {
			apiErr.Message = string(data[:min(len(data), 500)])
		}
		return apiErr
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("euronodes API: decode answer of %s: %w", path, err)
	}
	return nil
}

// Poll calls done every PollInterval until it returns true, fails, or ctx ends.
func (c *Client) Poll(ctx context.Context, done func(context.Context) (bool, error)) error {
	for {
		ok, err := done(ctx)
		if ok || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(c.PollInterval):
		}
	}
}
