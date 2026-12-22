# Euronodes Provider v1 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A Terraform provider that manages Euronodes VMs, projects, SSH keys, cloud-init recipes and VLANs.

**Architecture:** `internal/client` is a small HTTP client on the standard library. `internal/provider` holds one file per resource or data source. All tests run against an in-memory fake API.

**Tech Stack:** Go (version from `go.mod`), terraform-plugin-framework, terraform-plugin-testing, `net/http`, `httptest`.

**Spec:** `docs/superpowers/specs/2026-12-22-euronodes-provider-v1-design.md`

## Global Constraints

- Module path: `github.com/jabbrwcky/terraform-provider-euronodes`. Provider address: `registry.terraform.io/jabbrwcky/euronodes`.
- Default endpoint: `https://api.euronodes.com`. Header: `Authorization: Bearer <API key>`.
- Provider attributes: `api_key` (sensitive, fallback `EURONODES_API_KEY`), `endpoint` (optional).
- No new dependencies.
- `root_password` is sensitive. Do not log request or response bodies.
- No test calls the real API. Each test sets `endpoint` to the fake.
- Acceptance tests use `resource.UnitTest`, so `go test ./...` runs them without `TF_ACC`.
- Keep the MPL-2.0 `LICENSE` and the headers of files that come from the template. New files get no IBM header.
- API reference: https://kb.euronodes.com/api/ (beta).

- Commit after each task on the current branch.

## Review Focus

1. A VM order succeeds, but the VM does not appear before the timeout. The password stays in state, and no second VM is ordered (Task 5).
2. Two `euronodes_vm` blocks have the same name. Only one VM is ordered (Task 5).
3. A public key from `file()` has a trailing newline or another comment. The next plan is empty (Task 3).
4. A VM is deleted in the Euronodes panel. The next plan creates it again (Task 5).
5. The API answers 401, or an HTML error page. The user sees the status and the message (Task 1).

## Files

| Path | Content |
|---|---|
| `internal/client/client.go` | HTTP, errors, polling |
| `internal/provider/provider.go` | configuration and registration |
| `internal/provider/fake_api_test.go` | fake API, grows with each task |
| `internal/provider/data_sources.go` | three data sources |
| `internal/provider/{project,ssh_key,cloudinit_recipe,vlan}_resource.go` | one resource each |
| `internal/provider/vm_resource.go`, `vm_api.go` | Terraform logic, API logic for VMs |

Each resource has a `_test.go` file with the same name.

---

### Task 1: Rename the template, add the client and the provider

**Files:**
- Create: `internal/client/client.go`, `internal/client/client_test.go`, `internal/provider/fake_api_test.go`
- Modify: `go.mod`, `main.go`, `internal/provider/provider.go`, `internal/provider/provider_test.go`, `tools/tools.go`, `.github/CODEOWNERS`, `CHANGELOG.md`
- Delete: `.copywrite.hcl`, `internal/provider/example_*`, `examples/*/scaffolding_example/`, `docs/{actions,data-sources,ephemeral-resources,functions,resources}/example.md`

**Interfaces (produces):**

```go
func New(endpoint, apiKey, userAgent string) *Client // package client
type Client struct { PollInterval time.Duration; CreateMu sync.Mutex /* + private fields */ }
func (c *Client) Get(ctx context.Context, name string, q url.Values, out any) error
func (c *Client) RPC(ctx context.Context, name string, args any, out any) error // out may be nil
func (c *Client) Poll(ctx context.Context, done func(context.Context) (bool, error)) error
type APIError struct { Status int; Message, Details, Hint string }
func Eq(v any) string // "eq.<v>"
```

Resources and data sources get `*client.Client` as `ProviderData`. In tests, `newFake(t) *fakeAPI` starts an `httptest.Server`, and `f.providerConfig() string` returns the `provider "euronodes"` block. The fake supports `eq.` filters only. It records each RPC name in `f.calls`.

- [ ] **Step 1: Write the failing client tests**

```go
// TestGet: the server sees GET /MyVMs?vmid=eq.1 and "Authorization: Bearer k". The JSON decodes into out.
// TestRPC: the server sees POST /rpc/VmReset with body {"p_vmid":1}. An empty 204 body with out == nil gives no error.
func TestAPIError(t *testing.T) {
	// 401 with {"message":"JWT invalid"}: errors.As gives Status 401, and Error() contains "401" and "JWT invalid".
	// 502 with "<html>bad gateway</html>": Error() contains "502" and "bad gateway".
}
// TestRPCNoRetry: a 500 answer gives exactly one request.
// TestPoll: done returns true on the third call. A cancelled context returns ctx.Err().
```

- [ ] **Step 2: Run `go test ./internal/client/`.** Expected: FAIL, undefined `New`.
- [ ] **Step 3: Implement the client.** `http.Client` timeout 60 s. `PollInterval` defaults to 5 s. Errors follow the PostgREST shape `{message, details, hint}`, with the raw body (500 bytes at most) as fallback. A keyless request returns `{"message":"Unauthorized"}` with status 401. A request with an empty bearer token returns `{code, details, hint, message}`, where `details` and `hint` are null.
- [ ] **Step 4: Rename.** Change the module path, the provider type name to `euronodes`, and the address in `main.go`. In `tools/tools.go`, set `-provider-name euronodes` and remove `copywrite`. Run `cd tools && go mod tidy`. Set `CODEOWNERS` to `* @jabbrwcky`. Delete `.github/workflows/issue-comment-triage.yml` and `lock.yml`. Set the names in `META.d/_summary.yaml` to this project, or delete the file. Empty the changelog to `## 0.1.0 (Unreleased)`. Remove functions, ephemeral resources and actions from the provider.
- [ ] **Step 5: Write the failing provider tests** `TestProvider_missingAPIKey` (with `EURONODES_API_KEY` empty, `Configure` gives an error on `api_key`) and `TestProvider_envAPIKey` (no error). Call `Configure` directly with a `tfsdk.Config`.
- [ ] **Step 6: Implement `Configure`.** An unknown `api_key` or `endpoint` is an error. The user agent is `terraform-provider-euronodes/<version>`.
- [ ] **Step 7: Run `go build ./... && go test ./...`.** Expected: PASS. Then `grep -rniE 'scaffolding' --exclude-dir=.git --exclude-dir=docs .` shows hits in `README.md` and `examples/README.md` only.
- [ ] **Step 8: Commit** `feat: add Euronodes client and provider configuration`.

### Task 2: Data sources

**Files:** Create `internal/provider/data_sources.go`, `data_sources_test.go`. Modify `provider.go`, `fake_api_test.go`.

**Interfaces (consumes):** `client.Get`, `client.Eq`.

| Data source | Read | Optional filter | List attribute and fields |
|---|---|---|---|
| `euronodes_vm_plans` | `GetVMPrices` | `location` | `plans`: model, name, category, location, price (float), billing_cycle, base_cores, base_ram, base_disk, ip_price (float) |
| `euronodes_os_templates` | `NewOrderGetSystems` | `os_type` | `templates`: id (from `vmid`), name (from `tpl_name`), os_type, is_default |
| `euronodes_projects` | `MyProjects` | `name` | `projects`: id (from `project`), name, is_default |

- [ ] **Step 1: Write the failing acceptance tests**, one per data source. The fake holds two entries. With the filter set, the list has one entry with the expected field values.
- [ ] **Step 2: Run `TF_ACC=1 go test ./internal/provider/ -run DataSource -v`.** Expected: FAIL, unknown data source.
- [ ] **Step 3: Implement the three data sources.**
- [ ] **Step 4: Run the same command.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: add plan, template and project data sources`.

### Task 3: Project and SSH key

**Files:** Create `project_resource.go`, `ssh_key_resource.go` and tests. Modify `provider.go`, `fake_api_test.go`.

**`euronodes_project`:** `id` (computed, UUID), `name` (required), `is_default` (computed). `ValidateConfig` demands `^[A-Z0-9.,-]{1,15}$`. Calls: `MyProjectCreate{p_name}` (empty answer), `MyProjectRename{p_project,p_name}`, `MyProjectDelete{p_project}`. Read `MyProjects?project=eq.<id>`. Import by `id`.

**`euronodes_ssh_key`:** `id` (computed), `project_id` (required), `public_key` (required), `name` (optional, computed). Calls: `UploadSSHKeys{p_project,p_ssh_keys}`, `UpdateSSHKeyName{p_ssh_key_id,p_name}`, `DeleteSSHKeys{p_ssh_key_ids:[id]}`. Read `MySSHKeys`. Import by `id`.

- `func keyBody(s string) (string, error)` returns `"<type> <base64>"`. It accepts `ssh-ed25519`, `ssh-rsa`, `ecdsa-sha2-nistp256` and `ssh-dss`, on one line after `TrimSpace`.
- A plan modifier on `public_key` returns the prior value while `keyBody` matches, so a new comment gives no diff.
- A change of `project_id` or `keyBody(public_key)` replaces the key. A null prior value (after import) does not.
- Read keeps the state value of `public_key` while its `keyBody` equals the API value.

- [ ] **Step 1: Write the failing tests**

```go
// project: create, import with verify, rename in place (same id), destroy.
// project: an existing name gives ExpectError `already exists.*import`, and f.calls has no MyProjectCreate.
// project: name "web" gives ExpectError `UPPERCASE`.
// ssh key: public_key with "\n" at the end. The second plan is empty.
// ssh key: a changed comment only gives an empty plan.
// ssh key: an uploaded key gives ExpectError `already exists.*import`.
// ssh key: the fake drops the upload without an error. ExpectError `did not accept`.
// ssh key: rename in place, import, destroy.
// TestKeyBody: table with valid keys, a private key header, two lines, and "".
```

- [ ] **Step 2: Run `TF_ACC=1 go test ./internal/provider/ -run 'Project|SSHKey|KeyBody' -v`.** Expected: FAIL.
- [ ] **Step 3: Implement both resources.** Look for the name or key before the create. After the create, use `Poll` with a 1 minute context until the object is listed. A missing object on read removes it from state.
- [ ] **Step 4: Run the same command.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: add project and SSH key resources`.

### Task 4: Cloud-init recipe and VLAN

**Files:** Create `cloudinit_recipe_resource.go`, `vlan_resource.go` and tests. Modify `provider.go`, `fake_api_test.go`.

**`euronodes_cloudinit_recipe`:** `id` (computed, int64), `name`, `user_data` (both required). Calls: `VmCiRecipeCreate{p_name,p_userdata}` returns the id, `VmCiRecipeUpdate{p_id,p_name,p_userdata}`, `VmCiRecipesDelete{p_ids:[id]}`. Read `VmCiRecipeList?id=eq.<id>`.

**`euronodes_vlan`:** `id` (computed, int64, the tag), `note` (optional, 64 characters at most, checked in `ValidateConfig`). Calls: `VmVlanCreate{p_note}` returns the tag, `VmVlanNoteSet{p_tag,p_note}` (a removed note sends `""`), `VmVlanDel{p_tag}`. Read `VmVlans?tag=eq.<id>`. An empty note from the API is null.

- [ ] **Step 1: Write the failing tests.** For each resource: create, import with `ImportStateVerify`, update in place (same id), and destroy. For the VLAN, also remove the note and get an empty second plan, and reject a 65 character note.
- [ ] **Step 2: Run `TF_ACC=1 go test ./internal/provider/ -run 'Recipe|VLAN' -v`.** Expected: FAIL.
- [ ] **Step 3: Implement both resources.** Both import by number. A missing object on read removes it from state.
- [ ] **Step 4: Run the same command.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: add cloud-init recipe and VLAN resources`.

### Task 5: VM create, read, delete and import

**Files:** Create `vm_resource.go`, `vm_api.go`, `vm_resource_test.go`. Modify `provider.go`, `fake_api_test.go`.

**Attributes of `euronodes_vm`:**

| Attribute | Kind | API |
|---|---|---|
| `name` (4 characters at least), `plan`, `location` (no value check: the API has `DE`, which the docs omit) | required, replace | `name`, `model`, `region` |
| `template` | required | `tpl_name` to `p_tpl` |
| `project_id` | optional, computed | `p_project`, `project` |
| `dedicated_ipv4` (default true), `attach_keys` (default false), `permit_root_password` (default true) | optional, computed, replace | `p_dedicated_ip`, `p_attach_keys`, `p_permit_root_password` |
| `cloudinit_recipe_id`, `user_data` (sensitive) | optional, conflict with each other, replace | `p_cloudinit_id`, `p_cloudinit` |
| `vlan_tag` | optional | `vlan.tag` |
| `protected` | optional, computed, default false | `is_locked` |
| `id` (int64), `provisioned_id`, `ipv4`, `ipv6`, `mac` | computed | `vmid`, `provisioned_id`, `ip`, `ip6`, `mac` |
| `root_password` | computed, sensitive | answer of `VmCreate` |

The API cannot read back `template`, `dedicated_ipv4`, `attach_keys`, `permit_root_password`, `cloudinit_recipe_id` or `user_data`. A null `template` in prior state marks an imported VM. For an imported VM, a new value of these six does not replace or reinstall it.

**Interfaces (produces, in `vm_api.go`):**

```go
type vm struct { VMID int64; ProvisionedID, Name, Model, Region, IP, IP6, MAC, Project string; IsLocked bool; VLAN *struct{ Tag int64 } }
func findVM(ctx context.Context, c *client.Client, column string, value any) ([]vm, error) // MyVMs?<column>=eq.<value>
func templateID(ctx context.Context, c *client.Client, name string) (int64, error)        // exactly one match, or an error
func orderVM(ctx context.Context, c *client.Client, args map[string]any) (password string, err error)
func setProtected(ctx context.Context, c *client.Client, id int64, on bool) error         // VmProtectionsSet{p_vmids,p_state:1|0}, then poll
```

Checked on 2026-12-22 against the real API: `MyVMs.model` and `MyVMs.region` use the same codes as `GetVMPrices.model` and `location` (for example `K2R4`, `CZ`). The locations are `PT`, `CZ` and `DE`.

The poll interval comes from the package variable `pollInterval` (5 s), which `Configure` copies to the client. Tests set it to 1 ms.

**Rules:**

1. Create holds `c.CreateMu` from the name check until the VM is listed. The 15 minute timeout (`vmTimeout`) starts after Create has the lock.
2. An existing VM with the name stops the create before `VmCreate`.
3. `orderVM` retries only the message `VM creation already in progress`. After any other transport error or timeout, the diagnostic tells the user to look in the panel and import.
4. Save state with `root_password` and null computed values before you poll `MyVMs?name=eq.<name>`. A poll timeout returns an error that names `terraform untaint`.
5. Read with a null `id` looks by name. One match fills the state. No match keeps the state and adds a warning.
6. Delete with a null `id` deletes one match by name. Zero or several matches give an error and keep the state.
7. Read and Delete with an `id`: a missing VM is gone. A different `provisioned_id` with another name means gone. A different `provisioned_id` with the same name is an error that says to run `terraform state rm` and import. The provider never deletes that VM.
8. Delete sends `VmDelete{p_vmids:[id]}` and polls until the VM is gone.
9. Create applies `vlan_tag` with `VmVlanVmsAdd{p_vmids,p_tag}` and then `protected`, each with a poll.

- [ ] **Step 1: Write the failing tests.** The fake lists a new VM after two reads, and `f.hideNewVMs` stops that.

```go
// basic: create with template "Debian 13". id, ipv4 and root_password are set. p_tpl is the template id. Destroy empties the fake.
// duplicate: two resources with name "web-1". ExpectError `already exists`. f.count("VmCreate") == 1.
// inProgress: the fake answers "VM creation already in progress" once. The apply succeeds.
// neverAppears: short timeout (package variable vmTimeout). State holds root_password. The next apply gives an error, and f.count("VmCreate") == 1.
// deletedOutside: remove the VM from the fake. ExpectNonEmptyPlan with action create.
// reusedID: new provisioned_id, other name: plan creates, and the other VM survives. Same name: ExpectError `state rm`.
// protected: destroy gives ExpectError `protected`, and the VM survives. A last step removes protection.
// neverAppears also ends with a step that shows the VM in the fake, so that destroy succeeds.
// vlanAtCreate: vlan_tag is set in the fake.
// import: ImportStateVerify ignores the six unreadable attributes and root_password. A plan after import with template set has no replace.
// unknownTemplate: ExpectError `no template named`, and f.count("VmCreate") == 0.
```

- [ ] **Step 2: Run `TF_ACC=1 go test ./internal/provider/ -run VM -v`.** Expected: FAIL.
- [ ] **Step 3: Implement `vm_api.go` and `vm_resource.go`.** `replace` attributes use `RequiresReplaceIf`, and the six unreadable ones read prior `template` from `req.State`. `id`, `ipv4`, `ipv6`, `mac`, `provisioned_id` and `root_password` use `UseStateForUnknown`.
- [ ] **Step 4: Run the same command.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: add VM resource`.

### Task 6: VM updates

**Files:** Modify `vm_resource.go`, `vm_api.go`, `vm_resource_test.go`, `fake_api_test.go`.

Order in `Update`:

1. Do the identity check of rule 7.
2. If `protected` changes to false, call `setProtected` first.
3. A changed `project_id` calls `MyProjectSet{p_vmids,p_project}` and polls.
4. A changed `vlan_tag` calls `VmVlanNicDel{p_vmid}`, polls, then `VmVlanVmsAdd` and polls. A removed tag only detaches.
5. A changed `template` with a non-null prior value calls `VmRebuild{p_vmid,p_tpl,p_attach_keys}` and stores the new `root_password`.
6. If `protected` changes to true, call `setProtected` last. After a rebuild, first poll until `power_status` is `running`.

`ModifyPlan` handles a changed `template`:

- Require replacement when `user_data` or `cloudinit_recipe_id` is set, or when `os_type` of the new template is `Apps` or `Stacks`.
- In all other cases, mark `root_password` and `provisioned_id` unknown.
- With `permit_root_password = false`, add a warning: the API docs do not say whether a reinstall keeps this setting.

A reinstall can change `provisioned_id`, possibly after the apply ends. Set the private state key `rebuilt`. While it is set, Read accepts one new `provisioned_id` with the same vmid and name, stores it, and clears the key.

Add `PowerStatus string` to the `vm` struct.

After a failed step, save the values that the API holds now. The provider does not wait for the reinstall to end, because the API shows no signal for it.

- [ ] **Step 1: Write the failing tests**

```go
// rebuild: a new template keeps id, changes root_password, and calls VmRebuild once.
// rebuildProtected: protected stays true and the template changes. ExpectError `protected`.
// unprotectAndRebuild: in one apply, VmProtectionsSet comes before VmRebuild in f.calls.
// move: new project_id and vlan_tag update in place. VmVlanNicDel comes before VmVlanVmsAdd. A removed vlan_tag detaches.
// replace: a new name, plan or location gives plancheck action DestroyBeforeCreate.
// importThenTemplate: the first apply after import calls no VmRebuild.
// rebuildNewID: the fake changes provisioned_id on rebuild, once during the call and once after apply. The next plan is empty.
// rebuildUserData: a new template with user_data gives DestroyBeforeCreate.
// rebuildStack: a new template with os_type Stacks gives DestroyBeforeCreate.
// rebuildPasswordLogin: permit_root_password = false still applies. Test the warning with a direct ModifyPlan call.
```

- [ ] **Step 2: Run `TF_ACC=1 go test ./internal/provider/ -run VM -v`.** Expected: FAIL.
- [ ] **Step 3: Implement `Update` and `ModifyPlan`.**
- [ ] **Step 4: Run `TF_ACC=1 go test ./...`.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: update VMs in place and reinstall on template change`.

### Task 7: Documentation and release checks

**Files:** Create `examples/resources/euronodes_*/resource.tf` and `import.sh`, `examples/data-sources/euronodes_*/data-source.tf`. Modify `examples/provider/provider.tf`, `examples/README.md`, `README.md`. Generate `docs/`.

- [ ] **Step 1: Write the examples.** The VM example uses `attach_keys = true`, `permit_root_password = false` and `depends_on` on the SSH key.
- [ ] **Step 2: Add `MarkdownDescription` to each attribute.** The VM description names these three facts:

  - A replace or a reinstall loses the disk data.
  - The state holds the root password.
  - A removed `vlan_tag` detaches the VM.
- [ ] **Step 3: Rewrite `README.md`** with: configuration, one example, the beta status, development commands and the live checklist below.
- [ ] **Step 4: Run `make generate && make fmt && go vet ./... && TF_ACC=1 go test ./...`.** Expected: PASS, and `grep -rni scaffolding .` gives no hit outside `.git` and `docs/superpowers`.
- [ ] **Step 5: Commit** `docs: add provider documentation and examples`.

Live checklist (needs a real API key and costs money, run only on request):

1. A failed RPC call returns the same error body shape as a failed read.
2. Note whether `VmRebuild` changes `provisioned_id`, and whether it keeps `permit_root_password = false`.
3. A new VM in `MyVMs` accepts VLAN and protection changes immediately.
