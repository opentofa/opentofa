# nginx

<!-- BEGIN_TOFA_DOCS -->

A site served by nginx, on the Debian and Red Hat families.

## Variables

| Name | Description | Type | Default |
| --- | --- | --- | --- |
| `host` | Machine to serve the site from. | `host` | *required* |
| `name` | Name of the site, unique on the machine. | `string` | `"site"` |
| `port` | Port to listen on. | `number` | `8080` |
| `page` | Page of the site, in HTML. | `string` | *required* |

## Outputs

| Name | Description |
| --- | --- |
| `url` | Address of the site. |

## Actions

`NAME` is the name of the `module` block that calls this module.

| Command | Also done after a change of |
| --- | --- |
| `tofa run module.NAME.action.service_reload.nginx` | `file.site` |

## Types of resources

`directory`, `file`, `package`, `service`

<!-- END_TOFA_DOCS -->

## Example

```hcl
module "site" {
  source = "./modules/nginx"
  host   = host.web
  page   = "<h1>Hello</h1>\n"
}
```

`lab/config/` serves a site from two machines with it.
