# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris

host "node" {
  address = "192.0.2.10"
}

variables {
  host = host.node
}

run "default" {
  assert {
    condition     = download.k3s.url == "https://github.com/k3s-io/k3s/releases/download/v1.37.4%2Bk3s1/k3s"
    error_message = "The + of the release must be written %2B in an address."
  }
  assert {
    condition     = strcontains(file.config.content, "flannel-backend: none\n") && strcontains(file.config.content, "disable-kube-proxy: true\n")
    error_message = "The network must be left to another program."
  }
  assert {
    condition     = strcontains(file.config.content, "secrets-encryption: true\n") && file.config.mode == "0600"
    error_message = "The secrets of the cluster are not protected."
  }
  assert {
    condition     = !strcontains(command.cluster.delete, "/var/lib/rancher")
    error_message = "The data must be kept, unless asked."
  }
  assert {
    condition = output.kubectl == "/usr/local/bin/k3s kubectl" && output.kubeconfig == "/etc/rancher/k3s/k3s.yaml"
  }
}
