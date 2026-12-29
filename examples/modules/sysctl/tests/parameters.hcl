# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

host "web" {
  address = "192.0.2.10"
}

variables {
  host = host.web
}

run "default" {
  assert {
    condition     = length(output.parameters) == 0 && length(check.supported) == 0
    error_message = "A parameter is set without being asked."
  }
}
