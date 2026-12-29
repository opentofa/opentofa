# k3s

<!-- BEGIN_TOFA_DOCS -->

A server of a k3s cluster, without a network: another program provides it.

## Variables

| Name | Description | Type | Default |
| --- | --- | --- | --- |
| `host` | Machine to run the cluster on, with an amd64 processor. | `host` | *required* |
| `release` | Release of k3s. | `string` | `"v1.37.4+k3s1"` |
| `sha256` | SHA-256 of the k3s file of this release, for amd64. | `string` | `"ad6b0a993104a25431e33689048daa021c446e0dbe084da22ab3efe4cea65107"` |
| `api_names` | Other names and addresses of the API, for its certificate. | `list(string)` | `[]` |
| `token` | Secret that the servers of a cluster share, which makes it one of several servers. It is not changed afterwards. *Sensitive.* | `string` | *not shown* |
| `join` | Address of a server of the cluster to join, which needs the token. The first server has none. | `string` | `null` |
| `delete_data` | Whether the removal of the cluster deletes its data too. | `bool` | `false` |

A wrong value is refused, with one of these messages:

- `release`: A release looks like v1.2.3+k3s1.
- `api_names`: This is not a list of names and addresses.
- `token`: A token has at least 32 letters and digits.
- `join`: This is not the name or the IPv4 address of a server.

## Outputs

| Name | Description |
| --- | --- |
| `kubectl` | Command that acts on the cluster, as root on the machine. |
| `kubeconfig` | File of the machine with the credentials of the administrator. |

## Actions

`NAME` is the name of the `module` block that calls this module.

| Command | Also done after a change of |
| --- | --- |
| `tofa run module.NAME.action.service_restart.k3s` | `download.k3s`, `file.config`, `file.unit` |

## Types of resources

`check`, `command`, `directory`, `download`, `file`, `service`

<!-- END_TOFA_DOCS -->

## Example

```hcl
module "k3s" {
  source = "./modules/k3s"
  host   = host.web
}
```

## Good to know

- The cluster has no network of its own, no kube-proxy and no entrance: another
  module, such as [cilium](../cilium/README.md), gives them.
- `sha256` is the sum of the default `release`: change both together.
- The credentials do not leave the machine.
- After a removal, some rules of the kernel stay until it restarts.
