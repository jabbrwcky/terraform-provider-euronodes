# Terraform provider for Euronodes

This provider manages [Euronodes](https://kb.euronodes.com/api/) VMs, projects, SSH keys, cloud-init recipes and VLANs.

The Euronodes API is in beta. Its endpoints can change. The tests run against a fake API that follows the documentation, not against the real service.

## Requirements

- Terraform 1.0 or later
- Go, in the version that `go.mod` names

## Install a local build

The provider is not in the Terraform Registry.

1. Run `go install`.
2. Add this block to `~/.terraformrc`. Use the output of `go env GOPATH` in the path.

   ```hcl
   provider_installation {
     dev_overrides {
       "jabbrwcky/euronodes" = "/Users/you/go/bin"
     }
     direct {}
   }
   ```

## Use the provider

Set the environment variable `EURONODES_API_KEY` to your [API key](https://kb.euronodes.com/api/api-keys/my-api-key-create/).

```hcl
terraform {
  required_providers {
    euronodes = {
      source = "jabbrwcky/euronodes"
    }
  }
}

resource "euronodes_vm" "web" {
  name     = "web-1"
  plan     = "K2R4"
  location = "CZ"
  template = "Debian 13"
}
```

The [docs](docs/index.md) folder describes each resource and data source.

## Behavior to know

- A new `name`, `plan` or `location` replaces the VM. The disk data is lost.
- A new `template` reinstalls the VM, and the disk data is lost. With cloud-init input, or with an `Apps` or `Stacks` template, it replaces the VM.
- The state holds the root password. Protect your state file.
- VM names must be different from each other, so `create_before_destroy` does not work for VMs.
- If a new VM does not show in time, or its VLAN or protection fails, `apply` ends with a warning. The next `plan` or `apply` completes the work.
- A reinstall removes snapshots and extra disk space.
- A replacement deletes the old VM first. If Euronodes then refuses the order, for example for low balance or capacity, you have no VM.
- If Euronodes never builds an ordered VM, remove it with `terraform state rm`.
- A recipe that you delete and create again gets a new id, which replaces the VMs that use it. To keep them, use `ignore_changes`.

## Development

- `make test` runs all tests. They create nothing at Euronodes.
- `make generate` writes the documentation.

## Live checklist

These points need a real API key, and they cost money. They are not tested yet.

1. A failed RPC call returns the same error body shape as a failed read.
2. Note whether `VmRebuild` changes `provisioned_id`, and whether it keeps `permit_root_password = false`.
3. A new VM in `MyVMs` accepts VLAN and protection changes immediately.
