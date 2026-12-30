# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

# A site served by nginx, on the Debian and Red Hat families.

resource "package" "nginx" {
  host       = var.host
  name       = "nginx"
  privileged = true
}

resource "service" "nginx" {
  host       = var.host
  name       = "nginx"
  running    = true
  enabled    = true
  privileged = true
  depends_on = [package.nginx]
}

resource "directory" "root" {
  host       = var.host
  path       = "/usr/share/nginx/${var.name}"
  privileged = true
  depends_on = [package.nginx]
}

resource "file" "page" {
  host       = var.host
  path       = "${directory.root.path}/index.html"
  content    = var.page
  privileged = true
}

resource "file" "site" {
  host       = var.host
  path       = "/etc/nginx/conf.d/${var.name}.conf"
  content    = templatefile("site.conf.tpl", { port = var.port, root = directory.root.path })
  privileged = true
}

action "service_reload" "nginx" {
  host         = var.host
  name         = "nginx"
  privileged   = true
  triggered_by = [file.site]
}
