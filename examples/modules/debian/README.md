# debian

<!-- BEGIN_TOFA_DOCS -->

Debian on the disk of a machine that is started on the live system. The machine then
restarts, and the other resources of its host are applied to Debian.

## Variables

| Name | Description | Type | Default |
| --- | --- | --- | --- |
| `host` | Machine to install, whose `host_key` is the one that the live system shows on its console. | `host` | *required* |
| `device` | Disk to install, by a name that does not change: /dev/disk/by-id/NAME or /dev/disk/by-path/NAME. | `string` | *required* |
| `hostname` | Name of the machine. | `string` | *required* |
| `authorized_keys` | Public SSH keys that let root in. One of them is accepted by the live system. | `set(string)` | *required* |
| `root_size` | Size of the partition of the system, as in 40G. The rest is then a partition for the data. | `string` | `null` |
| `erase` | Fingerprint of what the disk holds, that the plan tells, when it is not empty. | `string` | `null` |
| `restart_timeout` | Seconds to wait for Debian after the restart. | `number` | `900` |

A wrong value is refused, with one of these messages:

- `authorized_keys`: Without any key, nobody could enter the machine.

## Outputs

None.

## Types of resources

`disk`, `system`

<!-- END_TOFA_DOCS -->

## Example

```hcl
host "web1" {
  address  = "10.0.0.11"
  user     = "root"
  host_key = "SHA256:PhMQDKrTjWAF6hCqWYzCXqUfWMXjUHGCPzOAQbcQdpM" # shown by the live system
}

module "debian" {
  source          = "./modules/debian"
  host            = host.web1
  device          = "/dev/disk/by-id/nvme-Samsung_SSD_980_S64DNX0R"
  hostname        = "web1"
  authorized_keys = ["ssh-ed25519 AAAA... laptop"]
}

resource "package" "nginx" {
  host = host.web1
  name = "nginx"
}
```

One `tofa apply` installs Debian, restarts the machine, then installs nginx.

## Good to know

- All that the disk holds is lost. A disk that is not empty is refused until `erase` has the fingerprint that
  the plan tells.
- `host_key` stays the one of the live system: tofa knows the one of Debian, and only accepts this one after the
  restart.
- Removing the module leaves Debian as it is, and tofa forgets its key: the plan shows the one to put in `host_key`.
