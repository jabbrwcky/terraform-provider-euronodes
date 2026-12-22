resource "euronodes_vm" "web" {
  name     = "web-1"
  plan     = "K2R4"
  location = "CZ"
  template = "Debian 13"

  project_id           = euronodes_project.web.id
  vlan_tag             = euronodes_vlan.backend.id
  attach_keys          = true
  permit_root_password = false
  protected            = true

  # attach_keys installs the keys that exist when the VM is created.
  depends_on = [euronodes_ssh_key.laptop]
}
