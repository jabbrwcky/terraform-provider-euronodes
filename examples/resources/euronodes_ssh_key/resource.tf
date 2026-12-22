resource "euronodes_ssh_key" "laptop" {
  project_id = euronodes_project.web.id
  public_key = file("~/.ssh/id_ed25519.pub")
}
