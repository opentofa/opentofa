# dns

<!-- BEGIN_TOFA_DOCS -->

A DNS server for what comes from one interface, such as the one of a VPN, on
the Debian family. The machine keeps its own DNS.

## Variables

| Name | Description | Type | Default |
| --- | --- | --- | --- |
| `host` | Machine that runs the server. | `host` | *required* |
| `interface` | Interface that the questions come from, and the only one that gets answers. It may not exist yet. | `string` | *required* |
| `name` | Name of the unit, of its account and of its directory in /etc. | `string` | `"dns"` |
| `hosts_directories` | Directories of the files that give the names, in the format of /etc/hosts. Their parents must exist. | `set(string)` | `[]` |
| `local_domains` | Domains that are only answered from these files: a question about them never leaves the machine. | `set(string)` | `[]` |
| `upstreams` | Addresses of the servers that answer for every other name. The default is the resolver of systemd on the machine. | `list(string)` | `["127.0.0.53"]` |

A wrong value is refused, with one of these messages:

- `interface`: This is not the name of an interface.
- `local_domains`: This is not the name of a domain.
- `upstreams`: A server is an IP address, with # and its port when it is not 53.

## Outputs

| Name | Description |
| --- | --- |
| `unit` | Unit of systemd that runs the server. |

## Actions

`NAME` is the name of the `module` block that calls this module.

| Command | Also done after a change of |
| --- | --- |
| `tofa run module.NAME.action.service_restart.dns` | `file.config`, `file.unit` |

## Types of resources

`directory`, `file`, `package`, `service`, `user`

<!-- END_TOFA_DOCS -->

## Example

```hcl
module "dns" {
  source            = "./modules/dns"
  host              = host.web
  interface         = "tun0"
  hosts_directories = ["/etc/dns-names"]
  local_domains     = ["home.example"]
}
```

The module makes the directories of `hosts_directories`. A file that changes there
is read at once.
