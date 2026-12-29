# sysctl

<!-- BEGIN_TOFA_DOCS -->

Parameters of the kernel, from named profiles and from explicit values.

## Variables

| Name | Description | Type | Default |
| --- | --- | --- | --- |
| `host` | Machine whose kernel is configured. | `host` | *required* |
| `profiles` | Named sets of parameters, the last one wins: security, network, memory, filesystem. | `list(string)` | `[]` |
| `parameters` | Values by name of parameter, which win over the profiles. | `map(string)` | `{}` |

A wrong value is refused, with one of these messages:

- `profiles`: The profiles are security, network, memory and filesystem.

## Outputs

| Name | Description |
| --- | --- |
| `parameters` | All the parameters that are set, by name. |

## Types of resources

`check`, `sysctl`

<!-- END_TOFA_DOCS -->

## Example

```hcl
module "sysctl" {
  source     = "./modules/sysctl"
  host       = host.web
  profiles   = ["security", "memory"]
  parameters = { "vm.swappiness" = 20 }
}
```

Nothing changes when the kernel does not have one of the parameters.
