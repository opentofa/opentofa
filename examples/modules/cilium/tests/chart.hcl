# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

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
