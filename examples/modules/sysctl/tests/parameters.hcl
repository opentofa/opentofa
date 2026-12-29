# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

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

run "parameters" {
  variables {
    parameters = { "net.ipv4.ip_forward" = 1 }
  }
  assert {
    condition = length(output.parameters) == 1 && sysctl.parameter["net.ipv4.ip_forward"].value == "1"
  }
  assert {
    condition     = strcontains(check.supported[0].command, "'net.ipv4.ip_forward'")
    error_message = "Nothing checks that the kernel has the parameter."
  }
}

run "profiles" {
  variables {
    profiles = ["security", "network", "memory", "filesystem"]
  }
  assert {
    condition = length(output.parameters) == 33 && output.parameters["fs.protected_symlinks"] == "1"
  }
}

run "parameters_win" {
  variables {
    profiles   = ["memory"]
    parameters = { "vm.swappiness" = 20 }
  }
  assert {
    condition = output.parameters["vm.swappiness"] == "20" && output.parameters["vm.dirty_ratio"] == "15"
  }
}

run "unknown_profile" {
  variables {
    profiles = ["nope"]
  }
  expect_error = "The profiles are security"
}

run "wrong_name" {
  variables {
    parameters = { swappiness = 10 }
  }
  expect_error = "not the name of a parameter"
}

run "value_on_two_lines" {
  variables {
    parameters = { "vm.swappiness" = "10\n20" }
  }
  expect_error = "one line"
}
