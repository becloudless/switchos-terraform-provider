# terraform-provider-switchos

> **Superseded.** Replaced by [switchkit](https://github.com/becloudless/switchkit) (board-independent API, drivers, Terraform provider and Prometheus exporter). No longer maintained.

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
  number. Also manages per-port VLAN ingress settings (`vlan_mode`,
  `vlan_receive`, `default_vlan_id`, `force_vlan_id`), per-port Port
  Isolation (`isolation_allowed_ports`), and per-port PoE
  (`poe_out`, `poe_priority`, `poe_voltage_level`, `poe_lldp_enabled`) on
  boards with PoE hardware (css610pi/css328p/css354); all `poe_*` fields
  read back as `null` on
  boards without PoE hardware.

`switchos_sys`, `switchos_snmp`, and `switchos_port` manage settings that
always exist on the device; destroying them only forgets them in Terraform
state; it does not reset the device. `switchos_vlan` performs a real
create/delete of the VLAN table entry.

### Board/firmware capability validation

Not every field on every resource is supported by every device: field
support varies by board, and can even vary by firmware version within
the same board (some fields declared in a board's API schema are
absent from a specific device's actual wire responses). Setting a
field the connected device doesn't support will fail `plan` with an
explicit error, e.g.:

```
Error: Field not supported by this device

  with switchos_vlan.test,
  on main.tf line 10, in resource "switchos_vlan" "test":
  10:   igmp_snooping = true

"igmp_snooping" is set in the configuration, but this device (board
CSS106P) does not expose this field - its most recent response did not
include it. Remove "igmp_snooping" from the configuration for this
device.
```

This is derived live from the connected device on every plan (via
`switchos-client`'s Get* calls) rather than a hardcoded per-board table
in the provider, so it stays accurate even across firmware variance -
but it can't catch a field that's unsupported if no comparable data
exists yet to check against (e.g. an empty VLAN table with no other
entries to sample from); in that narrow case the field is only caught
at `apply` time.

Name fields (`switchos_port`'s `name`, `switchos_vlan`'s `name`) are
also checked at `plan` time against the connected board's firmware
name-length limit (`switchos-client`'s `MaxNameLength` - 15 bytes on
Lite-dialect boards, 16 bytes on Classic-dialect boards). The device
itself doesn't reject an overlong name, it silently truncates it, which
without this check would otherwise only surface as a confusing
"Provider produced inconsistent result after apply" error at `apply`
time:

```
Error: Value too long for this device

  with switchos_port.poe_p7,
  on main.tf line 5, in resource "switchos_port" "poe_p7":
   5:   name = "7-CAP-lite salle technique"

"7-CAP-lite salle technique" is 27 bytes long, but "name" on this
device (board CSS610PI) allows at most 15 bytes. The device would
otherwise silently truncate it.
```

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
  members       = [1, 2]
}

resource "switchos_port" "port1" {
  port    = 1
  enabled = true
  name    = "uplink"
}

resource "switchos_port" "port2" {
  port            = 2
  enabled         = true
  poe_out         = "auto" # css610pi/css328p/css354 only
  vlan_mode       = "strict" # board-specific set of valid values, e.g. disabled/optional/enabled/strict
  vlan_receive    = "tagged"
  default_vlan_id = 20
  force_vlan_id   = false
  isolation_allowed_ports = [1, 9] # frames received on port 2 may only be forwarded to ports 1 and 9
}
```

## Notes

- The underlying SwOS API is page-based: the VLAN table and per-port link
  arrays are each replaced in a single PUT. `switchos_vlan` and
  `switchos_port` read-modify-write the whole table/array under a mutex, to
  avoid concurrent Terraform operations against the same device corrupting
  each other's writes.
- Enum-valued fields (e.g. `address_acquisition`, `port_cost_mode`,
  `igmp_version`, `speed_control`) are exposed as human-readable, validated
  strings backed by switchos-client's canonical enum types - not raw wire
  integers. Per-port flag fields that used to be raw bit-packed integers
  (e.g. `switchos_vlan`'s `members`) are exposed as a list of 1-based port
  numbers (e.g. `[1, 3, 4]`), not a raw bitmask integer or a per-port bool
  array. See each attribute's description and the corresponding board's
  openapi.json for exact value meanings.
