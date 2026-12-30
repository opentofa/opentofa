# firewall

<!-- BEGIN_TOFA_DOCS -->

Closes every port of a machine but the given ones, over IPv4 and IPv6, on the
distributions that have a package named nftables.

## Variables

| Name | Description | Type | Default |
| --- | --- | --- | --- |
| `host` | Machine to protect. | `host` | *required* |
| `tcp_ports` | TCP ports open to everyone. Keep the one of SSH. | `set(number)` | `[22]` |
| `udp_ports` | UDP ports open to everyone. | `set(number)` | `[]` |
| `trusted_interfaces` | Interfaces whose traffic is not filtered. They may not exist yet, and a final * matches every name that starts the same way. | `set(string)` | `[]` |
| `rollback` | Seconds, from 10 to 600, to open a new connection before the machine puts the former rules back. | `number` | `60` |

A wrong value is refused, with one of these messages:

- `tcp_ports`: A port is a whole number from 1 to 65535.
- `udp_ports`: A port is a whole number from 1 to 65535.
- `trusted_interfaces`: This is not the name of an interface.

## Outputs

| Name | Description |
| --- | --- |
| `table` | Table of nftables that holds the rules. |

## Types of resources

`nftables`, `package`

<!-- END_TOFA_DOCS -->

## Example

```hcl
module "firewall" {
  source             = "./modules/firewall"
  host               = host.web
  tcp_ports          = [22, 443]
  trusted_interfaces = ["tun*"]
}
```

## Good to know

- The rules are in their own table of nftables. Those that cut the access over SSH
  are undone.
- What comes from an interface that is not trusted is not routed to another one.
