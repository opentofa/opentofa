# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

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
    condition     = !strcontains(file.config.content, "token") && length(file.token) == 0
    error_message = "A cluster of one server needs no token."
  }
  assert {
    condition     = !strcontains(command.cluster.delete, "/var/lib/rancher")
    error_message = "The data must be kept, unless asked."
  }
  assert {
    condition = output.kubectl == "/usr/local/bin/k3s kubectl" && output.kubeconfig == "/etc/rancher/k3s/k3s.yaml"
  }
}

run "api_names" {
  variables {
    api_names = ["k3s.example.org", "192.0.2.10"]
  }
  assert {
    condition = strcontains(file.config.content, "tls-san: [\"k3s.example.org\",\"192.0.2.10\"]\n")
  }
}

run "first_server" {
  variables {
    token = "0123456789abcdef0123456789abcdef"
  }
  assert {
    condition     = strcontains(file.config.content, "token-file: /etc/rancher/k3s/token\ncluster-init: true\n")
    error_message = "The first server must make the cluster."
  }
  assert {
    condition     = file.token[0].mode == "0600" && length(command.member) == 0
    error_message = "The token must be for root only, and the first server never leaves by itself."
  }
}

run "other_server" {
  variables {
    token = "0123456789abcdef0123456789abcdef"
    join  = "192.0.2.10"
  }
  assert {
    condition     = strcontains(file.config.content, "server: https://192.0.2.10:6443\n") && !strcontains(file.config.content, "cluster-init")
    error_message = "Another server must join the first one."
  }
  assert {
    condition     = strcontains(command.member[0].delete, "--server=https://192.0.2.10:6443 delete node ")
    error_message = "A server must leave the cluster when it is removed."
  }
}

run "join_without_token" {
  variables {
    join = "192.0.2.10"
  }
  expect_error = "null value"
}

run "wrong_join" {
  variables {
    token = "0123456789abcdef0123456789abcdef"
    join  = "https://192.0.2.10"
  }
  expect_error = "not the name or the IPv4 address"
}

run "short_token" {
  variables {
    token = "secret"
  }
  expect_error = "at least 32 letters"
}

run "delete_data" {
  variables {
    delete_data = true
  }
  assert {
    condition = strcontains(command.cluster.delete, "rm -rf --one-file-system /var/lib/rancher/k3s ")
  }
}

run "wrong_sum" {
  variables {
    sha256 = "sha256:ad6b"
  }
  expect_error = "has 64 digits"
}

run "wrong_release" {
  variables {
    release = "1.37.4"
  }
  expect_error = "A release looks like v1.2.3+k3s1."
}

run "wrong_name" {
  variables {
    api_names = ["k3s.example.org", "a\nb"]
  }
  expect_error = "not a list of names"
}
