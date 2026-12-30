# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

# A web server on two machines. They are changed at the same time.
module "web" {
  source   = "../../examples/modules/nginx"
  for_each = toset(["node1", "node2"])
  host     = host.node[each.key]
  name     = "hello"
  port     = 8080
  page     = "<h1>Hello from ${each.key} (${var.environment})</h1>\n"
}

output "sites" {
  description = "Addresses of the web servers."
  value       = [for site in module.web : site.url]
}
