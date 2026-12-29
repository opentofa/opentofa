# ssh

<!-- BEGIN_TOFA_DOCS -->

Settings of the SSH server. When they fail or prevent a new connection, the
machine puts the previous ones back by itself.

## Variables

| Name | Description | Type | Default |
| --- | --- | --- | --- |
| `host` | Machine whose SSH server is configured, reached over SSH. | `host` | *required* |
| `settings` | Settings by sshd_config keyword, written as sshd -T prints them. A boolean is written yes or no. | `map(string)` | *required* |
| `name` | Name of the file in /etc/ssh/sshd_config.d. sshd keeps the first value it reads: it comes before the other files. | `string` | `"00-tofa"` |
| `service` | Unit of the SSH server: ssh on Debian, sshd on Red Hat. | `string` | `"ssh"` |
| `rollback` | Seconds to wait for a new connection before the machine puts the previous settings back, from 10 to 600. | `number` | `60` |

A wrong value is refused, with one of these messages:

- `settings`: A setting is a keyword and a value on one line.
- `settings`: This module does not manage Include, Match, Port, ListenAddress, AddressFamily and PubkeyAuthentication.
- `settings`: A keyword is given twice, with another case.
- `name`: The name of the file is made of letters, digits, \_ and -, without its extension.
- `service`: This is not the name of a unit.

## Outputs

| Name | Description |
| --- | --- |
| `path` | File of the settings. |

## Actions

`NAME` is the name of the `module` block that calls this module.

| Command | Also done after a change of |
| --- | --- |
| `tofa run module.NAME.action.command.reload` | `file.settings` |

## Types of resources

`file`

<!-- END_TOFA_DOCS -->

## Example

```hcl
module "ssh" {
  source   = "./modules/ssh"
  host     = host.web
  settings = { PasswordAuthentication = false, MaxAuthTries = 3 }
}
```

## Good to know

- After a reload, the module checks that sshd uses these settings. When it does
  not, or when no new connection succeeds, the former settings come back.
- The removal of the module deletes its file, then reloads the server. That is
  not undone if it prevents a new connection.
