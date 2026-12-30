# flux

<!-- BEGIN_TOFA_DOCS -->

Flux, installed once in a cluster: it can then upgrade itself. It applies a
directory of a public Git repository.

## Variables

| Name | Description | Type | Default |
| --- | --- | --- | --- |
| `host` | Machine of the cluster. | `host` | *required* |
| `kubectl` | Command that acts on the cluster, as root on the machine. | `string` | *required* |
| `release` | Release of Flux to install. | `string` | `"v2.10.2"` |
| `sha256` | SHA-256 of the install.yaml file of this release. | `string` | `"428a968ef6b2bcb3c2b9b99ec03add8cf2384374c2df3fedb2e8c32e3c8fc374"` |
| `patches` | Kustomize patches to apply to the files of Flux. | `any` | `[]` |
| `repository` | Public Git repository to follow, and its directory to apply. The commits must be signed by one of the public PGP keys, unless there is none. A tag is followed in place of the branch. | `object({ url = string, path = string, branch = optional(string, "main"), tag = optional(string), public_keys = list(string) })` | `null` |

A wrong value is refused, with one of these messages:

- `release`: A release looks like v1.2.3.
- `repository`: The repository has an HTTP address, without credentials.
- `repository`: The path is a directory of the repository, from its root.
- `repository`: This is not the name of a branch or of a tag.
- `repository`: The keys are public PGP keys, in text form.

## Outputs

None.

## Actions

`NAME` is the name of the `module` block that calls this module.

| Command | Also done after a change of |
| --- | --- |
| `tofa run module.NAME.action.command.repair` | nothing: only on demand |

## Types of resources

`check`, `command`, `directory`, `download`, `file`

<!-- END_TOFA_DOCS -->

## Example

With the modules [k3s](../k3s/README.md) and [cilium](../cilium/README.md):

```hcl
module "flux" {
  source     = "./modules/flux"
  host       = host.web
  kubectl    = module.k3s.kubectl
  depends_on = [module.cilium]
  repository = {
    url         = "https://github.com/example/cluster"
    path        = "clusters/one"
    public_keys = [file("signer.asc")]
  }
}
```

## Good to know

- `sha256` is the sum of the default `release`: change both together.
- Flux refuses the commits that none of the keys of `public_keys` signed.
  `public_keys = []` accepts commits that are not signed.
- A Flux that is there is left as it is. When it does not work any more, the action
  `repair` installs the given release again.
- What it follows is compared with the cluster at each plan.
- The removal of the module leaves Flux and what it applied in the cluster.
