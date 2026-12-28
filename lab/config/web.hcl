# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

locals {
  web = toset(["node1", "node2"])
}

# A web server on both machines. They are changed at the same time.
resource "package" "nginx" {
  for_each   = local.web
  host       = host.node[each.key]
  name       = "nginx"
  privileged = true
}

resource "service" "nginx" {
  for_each   = local.web
  host       = host.node[each.key]
  name       = "nginx"
  running    = true
  enabled    = true
  privileged = true
  depends_on = [package.nginx[each.key]]
}

resource "file" "site" {
  for_each   = local.web
  host       = host.node[each.key]
  path       = "/etc/nginx/conf.d/hello.conf"
  content    = "server {\n  listen 8080;\n  return 200 \"hello from ${each.key} (${var.environment})\\n\";\n}\n"
  privileged = true
  depends_on = [package.nginx[each.key]]
}

action "service_reload" "nginx" {
  for_each     = local.web
  host         = host.node[each.key]
  name         = "nginx"
  privileged   = true
  triggered_by = [file.site[each.key]]
}

output "sites" {
  description = "Addresses of the web servers."
  value       = [for name in local.web : "http://${host.node[name].address}:8080/"]
}
