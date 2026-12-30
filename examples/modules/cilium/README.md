# cilium

<!-- BEGIN_TOFA_DOCS -->

Cilium, installed once as the network of a cluster without one. Something else,
such as Flux, can then upgrade it: a cluster that has it is left as it is.

## Variables

| Name | Description | Type | Default |
| --- | --- | --- | --- |
| `host` | Machine of the cluster, with an amd64 processor. | `host` | *required* |
| `kubectl` | Command that acts on the cluster, as root on the machine. | `string` | *required* |
| `kubeconfig` | File of the machine with the credentials of the administrator. | `string` | *required* |
| `release` | Release of Cilium to install. | `string` | `"1.20.6"` |
| `sha256` | SHA-256 of the chart of this release. | `string` | `"f7039072dc5b78e038aa6327deb37f6e74f9a0a659b9a2113e9616aab750d46a"` |
| `values` | Values of the chart. The default ones suit k3s on one node, without kube-proxy. | `any` | `{ k8sServiceHost = "127.0.0.1", k8sServicePort = 6443, kubeProxyReplacement = true, ipam = { mode = "kubernetes" }, operator = { replicas = 1 } }` |
| `gateway_api` | Release of the Gateway API whose definitions are installed, and the SHA-256 of its standard-install.yaml. | `object({ release = string, sha256 = string })` | `null` |
| `helm` | Release of Helm that installs the chart, and the SHA-256 of its archive for amd64. | `object({ release = string, sha256 = string })` | `{ release = "v4.3.3", sha256 = "6cdf79e68da335e67f615c89c9ff090ff4733dbfef5ee8fd5f93ffbdd7460656" }` |

A wrong value is refused, with one of these messages:

- `release`: A release looks like 1.2.3.
- `gateway_api`: A release of the Gateway API looks like v1.2.3.
- `helm`: A release of Helm looks like v1.2.3.

## Outputs

| Name | Description |
| --- | --- |
| `release` | Release that a cluster without Cilium gets. |

## Types of resources

`archive`, `check`, `command`, `directory`, `download`, `file`

<!-- END_TOFA_DOCS -->

## Example

With the module [k3s](../k3s/README.md):

```hcl
module "cilium" {
  source     = "./modules/cilium"
  host       = host.web
  kubectl    = module.k3s.kubectl
  kubeconfig = module.k3s.kubeconfig
}
```

## Good to know

- `sha256` is the sum of the default `release`: change both together. So do
  the `release` and the `sha256` of `helm`.
- `values` replaces all the default values: the given ones are not added to them.
- Something else, such as Flux, can upgrade Cilium, with the same values.
- The removal of the module leaves Cilium in the cluster.
