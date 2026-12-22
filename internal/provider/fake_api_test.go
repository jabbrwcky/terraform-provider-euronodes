package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	pollInterval = time.Millisecond
	os.Exit(m.Run())
}

type row = map[string]any

// fakeAPI is an in-memory Euronodes API. Reads support eq. filters only.
type fakeAPI struct {
	mu     sync.Mutex
	server *httptest.Server
	tables map[string][]row
	rpc    map[string]func(args row) (any, error)
	calls  []string
	seq    int64
}

func newFake(t *testing.T) *fakeAPI {
	t.Helper()
	f := &fakeAPI{tables: map[string][]row{}, rpc: map[string]func(row) (any, error){}, seq: 100}
	f.server = httptest.NewServer(f)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeAPI) providerConfig() string {
	return fmt.Sprintf("provider \"euronodes\" {\n  api_key = \"k\"\n  endpoint = %q\n}\n", f.server.URL)
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fail := func(status int, msg string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(row{"message": msg})
	}
	if r.Header.Get("Authorization") != "Bearer k" {
		fail(401, "Unauthorized")
		return
	}
	if name, ok := strings.CutPrefix(r.URL.Path, "/rpc/"); ok {
		f.calls = append(f.calls, name)
		h := f.rpc[name]
		if h == nil {
			fail(404, "unknown function "+name)
			return
		}
		args := row{}
		_ = json.NewDecoder(r.Body).Decode(&args)
		out, err := h(args)
		switch {
		case err != nil:
			fail(400, err.Error())
		case out != nil:
			_ = json.NewEncoder(w).Encode(out)
		}
		return
	}
	out := []row{}
next:
	for _, rec := range f.tables[strings.TrimPrefix(r.URL.Path, "/")] {
		for col, v := range r.URL.Query() {
			if "eq."+fmt.Sprint(rec[col]) != v[0] {
				continue next
			}
		}
		out = append(out, rec)
	}
	_ = json.NewEncoder(w).Encode(out)
}

// count returns how often an RPC was called.
func (f *fakeAPI) count(name string) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c == name {
			n++
		}
	}
	return n
}
