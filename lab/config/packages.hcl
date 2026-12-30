# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

# The same package on every distribution.
resource "package" "tree" {
  for_each   = host.node
  host       = host.node[each.key]
  name       = "tree"
  privileged = true
}
