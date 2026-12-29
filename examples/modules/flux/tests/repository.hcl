# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

host "node" {
  address = "192.0.2.10"
}

variables {
  host    = host.node
  kubectl = "/usr/local/bin/k3s kubectl"
}

run "default" {
  assert {
    condition = download.install.url == "https://github.com/fluxcd/flux2/releases/download/v2.10.2/install.yaml"
  }
  assert {
    condition     = length(file.repository) == 0 && length(command.repository) == 0
    error_message = "Flux must follow nothing, unless asked."
  }
}
