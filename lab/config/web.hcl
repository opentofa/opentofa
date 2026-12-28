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
