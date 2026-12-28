# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

# A web server on both machines. They are changed at the same time.
resource "package" "nginx1" {
  host       = host.node1
  name       = "nginx"
  privileged = true
}

resource "service" "nginx1" {
  host       = host.node1
  name       = "nginx"
  running    = true
  enabled    = true
  privileged = true
  depends_on = [package.nginx1]
}

resource "package" "nginx2" {
  host       = host.node2
  name       = "nginx"
  privileged = true
}

resource "service" "nginx2" {
  host       = host.node2
  name       = "nginx"
  running    = true
  enabled    = true
  privileged = true
  depends_on = [package.nginx2]
}

resource "file" "site1" {
  host       = host.node1
  path       = "/etc/nginx/conf.d/hello.conf"
  content    = "server {\n  listen 8080;\n  return 200 \"hello from node1 (${var.environment})\\n\";\n}\n"
  privileged = true
  depends_on = [package.nginx1]
}

action "service_reload" "nginx1" {
  host         = host.node1
  name         = "nginx"
  privileged   = true
  triggered_by = [file.site1]
}

resource "file" "site2" {
  host       = host.node2
  path       = "/etc/nginx/conf.d/hello.conf"
  content    = "server {\n  listen 8080;\n  return 200 \"hello from node2 (${var.environment})\\n\";\n}\n"
  privileged = true
  depends_on = [package.nginx2]
}

action "service_reload" "nginx2" {
  host         = host.node2
  name         = "nginx"
  privileged   = true
  triggered_by = [file.site2]
}
