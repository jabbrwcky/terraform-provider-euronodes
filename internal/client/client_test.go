package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func serve(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return New(s.URL+"/", "k", "test")
}

func TestGet(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.String() != "/MyVMs?vmid=eq.1" || r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("got %s %s %q", r.Method, r.URL, r.Header.Get("Authorization"))
		}
		_, _ = io.WriteString(w, `[{"vmid":1}]`)
	})
	var out []struct {
		VMID int `json:"vmid"`
	}
	if err := c.Get(context.Background(), "MyVMs", map[string][]string{"vmid": {Eq(1)}}, &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].VMID != 1 {
		t.Fatalf("got %+v", out)
	}
}

func TestRPC(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.URL.Path != "/rpc/VmReset" || strings.TrimSpace(string(body)) != `{"p_vmid":1}` {
			t.Errorf("got %s %s %s", r.Method, r.URL.Path, body)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	if err := c.RPC(context.Background(), "VmReset", map[string]any{"p_vmid": 1}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestAPIError(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{401, `{"message":"JWT invalid"}`, "JWT invalid"},
		{502, "<html>bad gateway</html>", "bad gateway"},
	} {
		c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		})
		err := c.Get(context.Background(), "MyVMs", nil, &[]any{})
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != tc.status {
			t.Fatalf("got %v", err)
		}
		if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), http.StatusText(tc.status)) {
			t.Fatalf("message %q", err.Error())
		}
	}
}

func TestRPCNoRetry(t *testing.T) {
	n := 0
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		n++
		w.WriteHeader(500)
	})
	if err := c.RPC(context.Background(), "VmCreate", nil, nil); err == nil || n != 1 {
		t.Fatalf("err %v, requests %d", err, n)
	}
}

func TestPoll(t *testing.T) {
	c := New("http://unused", "k", "test")
	c.PollInterval = time.Millisecond
	n := 0
	if err := c.Poll(context.Background(), func(context.Context) (bool, error) { n++; return n == 3, nil }); err != nil || n != 3 {
		t.Fatalf("err %v, calls %d", err, n)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.Poll(ctx, func(context.Context) (bool, error) { return false, nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}
