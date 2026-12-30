# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

host "node" {
  address = "192.0.2.10"
}

variables {
  host       = host.node
  kubectl    = "/usr/local/bin/k3s kubectl"
  kubeconfig = "/etc/rancher/k3s/k3s.yaml"
}

run "default" {
  assert {
    condition = download.chart.url == "https://helm.cilium.io/cilium-1.20.6.tgz"
  }
  assert {
    condition     = strcontains(file.values.content, "\"kubeProxyReplacement\":true")
    error_message = "The cluster has no kube-proxy: Cilium must replace it."
  }
  assert {
    condition     = strcontains(command.cilium.create, "/helm install cilium ")
    error_message = "Another command than install could undo an upgrade."
  }
  assert {
    condition     = length(download.gateway_api) == 0 && length(command.gateway_api) == 0
    error_message = "The Gateway API must not be installed, unless asked."
  }
}

run "gateway_api" {
  variables {
    values      = { gatewayAPI = { enabled = true } }
    gateway_api = { release = "v1.6.3", sha256 = "356c2b8e286a964dc20995435659ad1095386329974793af10bbfe3eff977fe5" }
  }
  assert {
    condition = file.values.content == "{\"gatewayAPI\":{\"enabled\":true}}\n"
  }
  assert {
    condition = strcontains(command.gateway_api[0].create, download.gateway_api[0].path)
  }
}

run "wrong_sum" {
  variables {
    sha256 = "f703"
  }
  expect_error = "has 64 digits"
}

run "gateway_api_without_sum" {
  variables {
    gateway_api = { release = "v1.6.3" }
  }
  expect_error = "\"sha256\" is required"
}

run "wrong_release" {
  variables {
    release = "v1.20.6"
  }
  expect_error = "A release looks like 1.2.3."
}
