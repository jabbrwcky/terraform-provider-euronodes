resource "euronodes_cloudinit_recipe" "nginx" {
  name      = "nginx"
  user_data = <<-EOT
    #cloud-config
    packages: [nginx]
  EOT
}
