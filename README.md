# terraform-provider-switchos

A Terraform provider for MikroTik SwOS switches (CSS106, CSS318, CSS328,
CSS354, CSS610 families), built on top of the unified
[switchos-client](https://github.com/becloudless/switchos-client) Go client. The provider auto-detects
which board it's talking to and exposes a single, board-independent set of
resources; fields not supported by the connected board read back as `null`.

## Provider configuration

```hcl
terraform {
  required_providers {
    switchos = {
      source = "registry.terraform.io/becloudless/switchos"
    }
  }
}

provider "switchos" {
  host     = "192.168.88.1"
  username = "admin"
  password = ""
}
```

## Resources

- `switchos_sys` — device-wide identity, IP acquisition, bridge/STP, IGMP,
  and management-access settings. Singleton (declare one per device).
- `switchos_snmp` — device-wide SNMP settings. Singleton.
- `switchos_vlan` — one entry of the VLAN table, keyed by `vlan_id`.
- `switchos_port` — per-port link configuration, keyed by 1-based `port`
  number.

`switchos_sys`, `switchos_snmp`, and `switchos_port` manage settings that
always exist on the device; destroying them only forgets them in Terraform
state; it does not reset the device. `switchos_vlan` performs a real
create/delete of the VLAN table entry.

## Testing

Unit build/vet only need `go build ./...` / `go vet ./...` (no real
device required).

Acceptance tests (`internal/provider/*_acc_test.go`) validate the
provider end-to-end against a real MikroTik SwOS device. They're gated
behind the standard `TF_ACC` env var and are skipped entirely (not
failed) if unset or if the device is unreachable:

```sh
TF_ACC=1 go test ./internal/provider/... -run TestAcc -v
```

By default they target `192.168.88.3` with user `admin` / blank
password; override with `SWITCHOS_TEST_HOST`, `SWITCHOS_TEST_USERNAME`,
`SWITCHOS_TEST_PASSWORD`. `TestAccProvider_RealDevice` is non-mutating:
it reads the device's current `switchos_sys` identity first and applies
a config that reasserts that same value, so a successful run leaves the
device's configuration unchanged.


### Example

```hcl
resource "switchos_sys" "this" {
  identity      = "sw-rack1-01"
  igmp_snooping = true
}

resource "switchos_snmp" "this" {
  enabled   = true
  community = "public"
  location  = "rack1"
}

resource "switchos_vlan" "guest" {
  vlan_id       = 20
  igmp_snooping = true
  name          = "guest" # css318g/css328p/css354 only
}

resource "switchos_port" "port1" {
  port    = 1
  enabled = true
  name    = "uplink"
}
```

## Notes

- The underlying SwOS API is page-based: the VLAN table and per-port link
  arrays are each replaced in a single PUT. `switchos_vlan` and
  `switchos_port` read-modify-write the whole table/array under a mutex, to
  avoid concurrent Terraform operations against the same device corrupting
  each other's writes.
- Raw wire values (enums, bit-packed port masks) are exposed as-is rather
  than abstracted, matching switchos-client's own design. See each
  attribute's description and the corresponding board's openapi.json for
  exact value meanings.
