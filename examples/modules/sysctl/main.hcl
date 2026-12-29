# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

# Parameters of the kernel, from named profiles and from explicit values.

locals {
  # The profiles in the given order, then the explicit parameters, which win.
  requested  = merge(concat([for name in var.profiles : local.profiles[name]], [var.parameters])...)
  parameters = tomap({ for name, value in local.requested : name => tostring(value) })
}

# Nothing changes when the kernel does not have one of the parameters.
resource "check" "supported" {
  count      = length(local.parameters) > 0 ? 1 : 0
  host       = var.host
  command    = "sysctl -n ${join(" ", [for name in keys(local.parameters) : "'${name}'"])} > /dev/null"
  timeout    = 0
  privileged = true
}

resource "sysctl" "parameter" {
  for_each   = local.parameters
  host       = var.host
  name       = each.key
  value      = each.value
  privileged = true
  depends_on = [check.supported]
}
