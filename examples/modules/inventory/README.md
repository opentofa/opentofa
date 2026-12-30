# inventory

<!-- BEGIN_TOFA_DOCS -->

Hosts from the machines of an inventory, with labels for their site, rack, role and tags.

## Variables

| Name | Description | Type | Default |
| --- | --- | --- | --- |
| `machines` | Machines of the inventory. The id is the one that the inventory never changes; an address may have the length of its network. | `list(object({ id = string, name = string, address = optional(string), site = optional(string), rack = optional(string), role = optional(string), tags = optional(list(string), []), host_key = optional(string) }))` | *required* |
| `minimum` | Smallest number of machines that the inventory may give: with fewer, it did not answer all of them. | `number` | `1` |

A wrong value is refused, with one of these messages:

- `machines`: Each machine has an id.

## Outputs

| Name | Description |
| --- | --- |
| `hosts` | Machines by id, for the for_each of a host block: name, address, host_key and labels. |

<!-- END_TOFA_DOCS -->

## Example

An inventory in a file, whose first line has the names of the variable, such as
`id,name,address,site,rack,role`:

```hcl
module "inventory" {
  source   = "./modules/inventory"
  machines = csvdecode(file("machines.csv"))
}

host "machine" {
  for_each = module.inventory.hosts
  address  = each.value.address
  host_key = each.value.host_key
  labels   = each.value.labels
  lifecycle {
    max_removed = "5%"
  }
}
```

## With NetBox

The module knows no inventory: the data sources of any provider can give the machines. This is
for the provider `e-breuninger/netbox`, whose devices name their site, their rack, their role and
their address by number. The fingerprint of the SSH key is in a custom field,
`ssh_host_key`, that you add to NetBox:

```hcl
data "netbox_devices" "managed" {
  limit = 5000
  filters = [
    { name = "tag", value = "managed" },
    { name = "status", value = "active" },
  ]
  lifecycle {
    postcondition {
      condition     = length(self.devices) < 5000
      error_message = "NetBox has more machines than the limit: some are missing."
    }
  }
}

data "netbox_ip_addresses" "all" { limit = 5000 }
data "netbox_sites" "all" {}
data "netbox_racks" "all" {}
data "netbox_device_roles" "all" {}

locals {
  addresses = { for one in data.netbox_ip_addresses.all.ip_addresses : one.id => one.ip_address }
  sites     = { for one in data.netbox_sites.all.sites : one.id => one.slug }
  racks     = { for one in data.netbox_racks.all.racks : one.id => one.name }
  roles     = { for one in data.netbox_device_roles.all.device_roles : one.id => one.slug }
}

module "inventory" {
  source = "./modules/inventory"
  machines = [for one in data.netbox_devices.managed.devices : {
    id       = one.id
    name     = one.name
    address  = try(local.addresses[one.primary_ip4_id], null)
    site     = local.sites[one.site_id]
    rack     = try(local.racks[one.rack_id], null)
    role     = local.roles[one.role_id]
    tags     = one.tags
    host_key = try(one.custom_fields["ssh_host_key"], null)
  }]
}
```

- The provider gives 1000 objects by default, and says nothing when there are more: set
  `limit`, and check it as above. An address that is missing is then refused by the module.
- A token that cannot write is enough.

## Good to know

- Use the identifier of the inventory as `id`, not a name: it is the key of the host, and a machine
  that is renamed or gets another address then keeps what it has.
- A machine without an address, an identifier or an address that is there twice, and fewer machines
  than `minimum` stop the plan. None is left out in silence, as it would lose its resources.
- A tag `NAME` is the label `tag_NAME=yes`. What the inventory does not tell has no label.
