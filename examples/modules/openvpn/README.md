# openvpn

<!-- BEGIN_TOFA_DOCS -->

An OpenVPN server that gives access to its machine only, on the Debian family.
The private keys are made on the machine: tofa never reads them.

## Variables

| Name | Description | Type | Default |
| --- | --- | --- | --- |
| `host` | Machine to run the server on. | `host` | *required* |
| `endpoint` | Name or IPv4 address that the devices connect to. | `string` | *required* |
| `devices` | Devices allowed on the VPN: their name, and the last number of their address, from 2 to 254. | `map(number)` | `{}` |
| `name` | Name of the server, unique on the machine. | `string` | `"vpn"` |
| `port` | UDP port to listen on. | `number` | `1194` |
| `network` | First three numbers of the network of the VPN, a /24. The server has its first address. | `string` | `"10.8.0"` |
| `interface` | Network interface of the VPN on the machine. | `string` | `"tun0"` |
| `dns_domain` | Domain whose names the devices ask to the server, where a DNS server must answer. | `string` | `null` |

A wrong value is refused, with one of these messages:

- `endpoint`: The endpoint is a name or an IPv4 address, in lower case.
- `devices`: The name of a device is made of at most 32 letters, digits and -.
- `devices`: The number of a device is from 2 to 254.
- `devices`: Two devices have the same number.
- `name`: The name of the server is made of at most 15 letters, digits and -.
- `port`: A port is a whole number from 1 to 65535.
- `network`: The network is made of three numbers from 0 to 255, such as 10.8.0.
- `interface`: This is not the name of an interface.
- `dns_domain`: This is not the name of a domain, in lower case.

## Outputs

| Name | Description |
| --- | --- |
| `address` | Address of the server in the VPN. |
| `devices` | Addresses of the devices in the VPN. |
| `profiles` | Commands that print the profile of each device on the machine. A profile holds a private key. |

## Actions

`NAME` is the name of the `module` block that calls this module.

| Command | Also done after a change of |
| --- | --- |
| `tofa run module.NAME.action.service_restart.server` | `file.server`, `command.server`, `command.tls_crypt` |

## Types of resources

`check`, `command`, `directory`, `file`, `package`, `service`, `user`

<!-- END_TOFA_DOCS -->

## Example

```hcl
module "vpn" {
  source   = "./modules/openvpn"
  host     = host.web
  endpoint = "vpn.example.org"
  devices  = { laptop = 2, phone = 3 }
}
```

## Good to know

- The firewall must open the UDP port.
- Neither the plan nor the state has the private keys. A profile holds the one of
  its device: the command of the output `profiles` is the only thing that takes it
  out of the machine.
- A device that is removed from `devices` is disconnected, and its certificate is
  revoked. To give one new keys, delete `/etc/openvpn/NAME/devices/DEVICE.keys` on
  the machine and apply.
- `destroy` deletes all the keys: the profiles are then worth nothing.
