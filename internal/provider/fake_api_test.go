package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestMain(m *testing.M) {
	pollInterval = time.Millisecond
	listTimeout = 200 * time.Millisecond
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

// find returns the index of the row with the given column value, or -1.
func (f *fakeAPI) find(table, col string, v any) int {
	for i, rec := range f.tables[table] {
		if fmt.Sprint(rec[col]) == fmt.Sprint(v) {
			return i
		}
	}
	return -1
}

func (f *fakeAPI) remove(table, col string, v any) {
	if i := f.find(table, col, v); i >= 0 {
		f.tables[table] = append(f.tables[table][:i], f.tables[table][i+1:]...)
	}
}

func (f *fakeAPI) projects() {
	f.rpc["MyProjectCreate"] = func(a row) (any, error) {
		if f.find("MyProjects", "name", a["p_name"]) < 0 {
			f.seq++
			f.tables["MyProjects"] = append(f.tables["MyProjects"], row{"project": fmt.Sprintf("p-%d", f.seq), "name": a["p_name"], "is_default": false})
		}
		return nil, nil
	}
	f.rpc["MyProjectRename"] = func(a row) (any, error) {
		i := f.find("MyProjects", "project", a["p_project"])
		if i < 0 {
			return nil, errors.New("Project not found")
		}
		f.tables["MyProjects"][i]["name"] = a["p_name"]
		return nil, nil
	}
	f.rpc["MyProjectDelete"] = func(a row) (any, error) {
		f.remove("MyProjects", "project", a["p_project"])
		return nil, nil
	}
}

// sshKeys accepts uploads, except while drop is true.
func (f *fakeAPI) sshKeys(drop bool) {
	f.rpc["UploadSSHKeys"] = func(a row) (any, error) {
		if !drop {
			key := a["p_ssh_keys"].(string)
			fields := strings.Fields(key)
			name := ""
			if len(fields) > 2 {
				name = fields[2]
			}
			f.seq++
			f.tables["MySSHKeys"] = append(f.tables["MySSHKeys"], row{"id": fmt.Sprintf("k-%d", f.seq), "name": name, "ssh_key": key})
		}
		return nil, nil
	}
	f.rpc["UpdateSSHKeyName"] = func(a row) (any, error) {
		if i := f.find("MySSHKeys", "id", a["p_ssh_key_id"]); i >= 0 {
			f.tables["MySSHKeys"][i]["name"] = a["p_name"]
		}
		return nil, nil
	}
	f.rpc["DeleteSSHKeys"] = func(a row) (any, error) {
		for _, id := range a["p_ssh_key_ids"].([]any) {
			f.remove("MySSHKeys", "id", id)
		}
		return nil, nil
	}
}

// rows returns the number of rows in a table.
func (f *fakeAPI) rows(table string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.tables[table])
}

// destroyed checks that a table is empty after the test destroyed its resources.
func (f *fakeAPI) destroyed(table string) func(*terraform.State) error {
	return func(*terraform.State) error {
		if n := f.rows(table); n != 0 {
			return fmt.Errorf("%s still has %d rows", table, n)
		}
		return nil
	}
}

func (f *fakeAPI) recipes() {
	f.rpc["VmCiRecipeCreate"] = func(a row) (any, error) {
		f.seq++
		f.tables["VmCiRecipeList"] = append(f.tables["VmCiRecipeList"], row{"id": f.seq, "name": a["p_name"], "userdata": a["p_userdata"]})
		return f.seq, nil
	}
	f.rpc["VmCiRecipeUpdate"] = func(a row) (any, error) {
		i := f.find("VmCiRecipeList", "id", a["p_id"])
		if i < 0 {
			return nil, errors.New("Recipe not found")
		}
		f.tables["VmCiRecipeList"][i]["name"] = a["p_name"]
		f.tables["VmCiRecipeList"][i]["userdata"] = a["p_userdata"]
		return nil, nil
	}
	f.rpc["VmCiRecipesDelete"] = func(a row) (any, error) {
		for _, id := range a["p_ids"].([]any) {
			f.remove("VmCiRecipeList", "id", id)
		}
		return nil, nil
	}
}

func (f *fakeAPI) vlans() {
	f.rpc["VmVlanCreate"] = func(a row) (any, error) {
		f.seq++
		f.tables["VmVlans"] = append(f.tables["VmVlans"], row{"tag": f.seq, "note": a["p_note"]})
		return f.seq, nil
	}
	f.rpc["VmVlanNoteSet"] = func(a row) (any, error) {
		i := f.find("VmVlans", "tag", a["p_tag"])
		if i < 0 {
			return nil, errors.New("VLAN does not belong to you")
		}
		f.tables["VmVlans"][i]["note"] = a["p_note"]
		return true, nil
	}
	f.rpc["VmVlanDel"] = func(a row) (any, error) {
		f.remove("VmVlans", "tag", a["p_tag"])
		return true, nil
	}
}
