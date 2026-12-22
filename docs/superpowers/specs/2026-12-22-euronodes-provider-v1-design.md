# Euronodes Terraform provider, version 1

Status: approved on 2026-12-22.

## Intent

Manage Euronodes servers as code with Terraform. API documentation: https://kb.euronodes.com/api/

## Scope

Resources: `euronodes_vm`, `euronodes_project`, `euronodes_ssh_key`, `euronodes_cloudinit_recipe`, `euronodes_vlan`.

Data sources: VM plans (`GetVMPrices`), OS templates (`NewOrderGetSystems`), projects (`MyProjects`).

Not in version 1: firewall templates and rules, S3, users, snapshots, backups, power control, API keys.

## Approaches

1. Plugin Framework with a hand-written client on `net/http`. The template already uses the framework. This is the selected approach.
2. A client generated from an API description. Euronodes publishes none, so this is not possible.
3. The older Plugin SDK. It gives no benefit for a new provider.

## Constraints from the API

- The API is in beta, and endpoints can change.
- The base URL is `https://api.euronodes.com`. Reads are `GET /<Name>` with filters such as `?vmid=eq.1`. Writes are `POST /rpc/<Name>`.
- Each request sends `Authorization: Bearer <API key>`.
- Most changes run in the background. The provider polls until it sees the change, with a timeout.

## Provider

- `api_key`: sensitive, with the environment variable `EURONODES_API_KEY` as fallback.
- `endpoint`: optional, for tests.
- The module path is `github.com/jabbrwcky/terraform-provider-euronodes`.
- Remove the example code and all template names, including the HashiCorp entries in `CODEOWNERS`.

## VM

### Create

1. `VmCreate` returns only `root_password`. It returns no VM ID.
2. The account can create one VM at a time. Hold a provider-wide lock until the new VM is in `MyVMs`.
3. If a VM with the same name exists, refuse the create.
4. Record the existing IDs, create, then poll `MyVMs` by name for a new ID.
5. Save the password before you poll. Read and delete must handle a VM that has no ID yet.
6. Retry the answer `VM creation already in progress`. Do not retry a create that timed out, because Euronodes bills each VM. Before each attempt, look for the name again.
7. After Euronodes accepts the order, report later failures as warnings. An error marks the VM for replacement, and Terraform then buys a second one.

### Identity

Euronodes can use a `vmid` again. Store `provisioned_id`, and compare it on read and before delete or reinstall.

### Changes

| Change | Effect |
|---|---|
| name, plan, location | replace the VM |
| OS template | reinstall with `VmRebuild`: same ID and IP, the disk is wiped. See the exceptions below |
| `user_data`, recipe, `attach_keys`, `permit_root_password`, `dedicated_ipv4` | replace the VM |
| project | `MyProjectSet` |
| `vlan_tag` | detach, poll, attach, poll |
| `protected` | `VmProtectionsSet` |

`protected` maps to `is_locked`. The API refuses to delete or reinstall a protected VM.

The root password is in the Terraform state, marked as sensitive.

## Other resources

- Project: `MyProjectCreate` gives no error for an existing name. Look for the name first. If it exists, report an error that suggests import.
- SSH key: `UploadSSHKeys` skips invalid and duplicate keys without an error. Look for the key before and after upload, by key type and key body. The API does not show the project of a key, so Terraform cannot detect a moved key.
- VLAN: `VmVlanCreate` returns the tag. The limit is 5 per account.
- Cloud-init recipe: create, read, update, delete.

## Tests

Unit and acceptance tests use a fake API built with `httptest`. Tests against the real API run only on request, because they cost money.

## Details added after approval

These points were not in the approved summary. If you disagree, change them.

- The VM takes the template name, not the template ID. When Euronodes rebuilds a template, the ID changes. `MyVMs` does not show the template.
- The API cannot read back the template, cloud-init input, `attach_keys` or `permit_root_password`. After an import, the first value in the configuration does not replace or reinstall the VM.
- `attach_keys` creates no Terraform dependency on SSH keys. The VM example uses `depends_on`.
- `VmRebuild` takes no cloud-init input and cannot install `Apps` or `Stacks` templates. In these two cases, a new template replaces the VM, and the ID and IP change.
- A change of the settings that only `VmCreate` accepts replaces the VM and wipes its disk.
