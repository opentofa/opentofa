# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>

# Cilium, installed once as the network of a cluster without one. Something else,
# such as Flux, can then upgrade it: a cluster that has it is left as it is.

locals {
  directory = "/usr/local/share/cilium"
  # A cluster that does not answer is not one without Cilium.
  answers = "${var.kubectl} get --raw /readyz >/dev/null || exit 75"
}

resource "directory" "cilium" {
  host       = var.host
  path       = local.directory
  privileged = true
}

resource "download" "chart" {
  host       = var.host
  path       = "${directory.cilium.path}/cilium.tgz"
  url        = "https://helm.cilium.io/cilium-${var.release}.tgz"
  sha256     = var.sha256
  privileged = true
}

resource "download" "helm" {
  host       = var.host
  path       = "${directory.cilium.path}/helm.tar.gz"
  url        = "https://get.helm.sh/helm-${var.helm.release}-linux-amd64.tar.gz"
  sha256     = var.helm.sha256
  privileged = true
}

resource "archive" "helm" {
  host       = var.host
  path       = "${directory.cilium.path}/helm"
  source     = download.helm.path
  sha256     = download.helm.sha256
  strip      = 1
  privileged = true
}

# JSON is YAML too.
resource "file" "values" {
  host       = var.host
  path       = "${directory.cilium.path}/values.json"
  mode       = "0600"
  content    = "${jsonencode(var.values)}\n"
  privileged = true
}

resource "download" "gateway_api" {
  count      = var.gateway_api == null ? 0 : 1
  host       = var.host
  path       = "${directory.cilium.path}/gateway-api.yaml"
  url        = "https://github.com/kubernetes-sigs/gateway-api/releases/download/${var.gateway_api.release}/standard-install.yaml"
  sha256     = var.gateway_api.sha256
  privileged = true
}

# Before Cilium, which looks for them when it starts.
resource "command" "gateway_api" {
  count      = var.gateway_api == null ? 0 : 1
  host       = var.host
  unless     = "${local.answers}; ${var.kubectl} get crd gateways.gateway.networking.k8s.io"
  create     = "${var.kubectl} apply --server-side --filename ${download.gateway_api[0].path}"
  privileged = true
}

# "install" refuses a cluster that already has a release: it never undoes an upgrade.
resource "command" "cilium" {
  host       = var.host
  unless     = "${local.answers}; ${var.kubectl} --namespace kube-system get daemonset cilium"
  create     = "${archive.helm.path}/helm install cilium ${download.chart.path} --kubeconfig ${var.kubeconfig} --namespace kube-system --values ${file.values.path}"
  privileged = true
  depends_on = [command.gateway_api]
}

# The node waits for its network. Alone, it is not enough: the configuration of
# a former Cilium makes it ready too early.
resource "check" "node" {
  host       = var.host
  command    = "${var.kubectl} --namespace kube-system rollout status daemonset/cilium --timeout=10s && ${var.kubectl} wait node --all --for=condition=Ready --timeout=5s"
  timeout    = 300
  privileged = true
  depends_on = [command.cilium]
}
