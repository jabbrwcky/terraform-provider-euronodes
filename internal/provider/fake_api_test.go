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
	rebuildStartTimeout = 50 * time.Millisecond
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

	// New VMs stay in pending for two reads of MyVMs, or while hideNewVMs is set.
	pending    []row
	delay      int
	hideNewVMs bool
	busy       int // VmCreate calls that answer "in progress"
	createArgs row

	failNewReads int           // MyVMs reads that answer 502 after VmCreate
	failReads    int           // remaining ones
	bare         bool          // list new VMs without provisioned_id and project
	deleteDelay  time.Duration // how long a deleted VM stays listed
	power        []string      // power_status of the first VM, one per read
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
	if r.URL.Path == "/MyVMs" && len(f.pending) > 0 && !f.hideNewVMs {
		if f.delay--; f.delay < 0 {
			f.tables["MyVMs"] = append(f.tables["MyVMs"], f.pending...)
			f.pending = nil
		}
	}
	if r.URL.Path == "/MyVMs" {
		if f.failReads > 0 {
			f.failReads--
			fail(502, "bad gateway")
			return
		}
		if len(f.power) > 0 && len(f.tables["MyVMs"]) > 0 {
			f.tables["MyVMs"][0]["power_status"], f.power = f.power[0], f.power[1:]
		}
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

// list reads a JSON array argument.
func list(v any) []any {
	l, _ := v.([]any)
	return l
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
			key, _ := a["p_ssh_keys"].(string)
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
		for _, id := range list(a["p_ssh_key_ids"]) {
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
		for _, id := range list(a["p_ids"]) {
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

func (f *fakeAPI) vms() {
	f.tables["GetVMPrices"] = []row{
		{"model": "K2R4", "location": "CZ"},
		{"model": "K4R8", "location": "CZ"},
		{"model": "K4R8", "location": "DE"},
	}
	f.tables["NewOrderGetSystems"] = []row{
		{"vmid": 103, "tpl_name": "Debian 13", "os_type": "debian"},
		{"vmid": 101, "tpl_name": "Ubuntu 24.04", "os_type": "ubuntu"},
		{"vmid": 139, "tpl_name": "Docker (Debian)", "os_type": "Stacks"},
	}
	// vm returns a listed VM, or an error for an unknown id.
	vm := func(id any) (row, error) {
		if i := f.find("MyVMs", "vmid", id); i >= 0 {
			return f.tables["MyVMs"][i], nil
		}
		return nil, errors.New("One or more VMs not found")
	}
	f.rpc["VmCreate"] = func(a row) (any, error) {
		if f.busy > 0 || len(f.pending) > 0 && !f.hideNewVMs {
			f.busy = max(f.busy-1, 0)
			return nil, errors.New("VM creation already in progress")
		}
		f.createArgs = a
		f.seq++
		project := a["p_project"]
		if project == nil {
			project = "p-default"
		}
		f.pending = append(f.pending, row{
			"vmid": f.seq, "provisioned_id": fmt.Sprintf("u-%d", f.seq), "name": a["p_name"], "model": a["p_model"],
			"region": a["p_location"], "project": project, "ip": "203.0.113.10", "ip6": "2001:db8::10",
			"mac": "aa:bb", "is_locked": false, "vlan": nil, "power_status": "running",
		})
		f.delay = 2
		f.failReads = f.failNewReads
		if f.bare {
			v := f.pending[len(f.pending)-1]
			delete(v, "provisioned_id")
			delete(v, "project")
			v["model"], v["region"] = "", ""
		}
		return row{"root_password": fmt.Sprintf("pw-%d", f.seq)}, nil
	}
	f.rpc["VmDelete"] = func(a row) (any, error) {
		for _, id := range list(a["p_vmids"]) {
			v, err := vm(id)
			if err != nil {
				return nil, err
			}
			if v["is_locked"] == true {
				return nil, fmt.Errorf("VM %v is protected", id)
			}
			if f.deleteDelay > 0 {
				time.AfterFunc(f.deleteDelay, func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					f.remove("MyVMs", "vmid", id)
				})
				continue
			}
			f.remove("MyVMs", "vmid", id)
		}
		return "ok", nil
	}
	f.rpc["VmProtectionsSet"] = func(a row) (any, error) {
		for _, id := range list(a["p_vmids"]) {
			v, err := vm(id)
			if err != nil {
				return nil, err
			}
			v["is_locked"] = a["p_state"] == float64(1)
		}
		return "ok", nil
	}
	f.rpc["VmVlanVmsAdd"] = func(a row) (any, error) {
		for _, id := range list(a["p_vmids"]) {
			v, err := vm(id)
			if err != nil {
				return nil, err
			}
			if v["vlan"] == nil { // a VM on a VLAN is skipped
				v["vlan"] = row{"tag": a["p_tag"]}
			}
		}
		return true, nil
	}
}

// set changes a column of the first VM.
func (f *fakeAPI) set(col string, v any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tables["MyVMs"][0][col] = v
}

// vmUpdates adds the calls that change an existing VM. With newID, a reinstall changes provisioned_id.
func (f *fakeAPI) vmUpdates(newID bool) {
	vm := func(id any) (row, error) {
		if i := f.find("MyVMs", "vmid", id); i >= 0 {
			return f.tables["MyVMs"][i], nil
		}
		return nil, errors.New("VM not found")
	}
	f.rpc["VmRebuild"] = func(a row) (any, error) {
		v, err := vm(a["p_vmid"])
		if err != nil {
			return nil, err
		}
		if v["is_locked"] == true {
			return nil, errors.New("VM is protected")
		}
		f.seq++
		if newID {
			v["provisioned_id"] = fmt.Sprintf("u-%d", f.seq)
		}
		return row{"root_password": fmt.Sprintf("pw-%d", f.seq)}, nil
	}
	f.rpc["MyProjectSet"] = func(a row) (any, error) {
		for _, id := range list(a["p_vmids"]) {
			v, err := vm(id)
			if err != nil {
				return nil, err
			}
			v["project"] = a["p_project"]
		}
		return nil, nil
	}
	f.rpc["VmVlanNicDel"] = func(a row) (any, error) {
		v, err := vm(a["p_vmid"])
		if err != nil {
			return nil, err
		}
		v["vlan"] = nil
		return true, nil
	}
}

// order returns the position of the last call of an RPC, or -1.
func (f *fakeAPI) order(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.calls) - 1; i >= 0; i-- {
		if f.calls[i] == name {
			return i
		}
	}
	return -1
}
