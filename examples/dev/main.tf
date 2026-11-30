terraform {
  required_providers {
    switchos = {
      source = "registry.terraform.io/becloudless/switchos"
    }
  }
}

provider "switchos" {
  host     = "192.168.88.3"
  username = "admin"
  password = ""
}

resource "switchos_sys" "test" {
  identity = "switch"
  # The following fields aren't supported by this device's board
  # (css106p @ 192.168.88.3 - an unmanaged-ish switch with no
  # STP/IGMP/static-IP config page). Setting them causes "Provider
  # produced inconsistent result after apply": PutSys silently drops
  # them and the post-write GetSys reads back null, which conflicts
  # with the non-null value Terraform planned. Left here as reference
  # for boards that DO support them (css610pi/css610g/css328p/css354).
  # static_ip_address          = "192.168.88.3"
  # address_acquisition        = "dhcp_with_fallback" # one of: dhcp_with_fallback, static, dhcp_only
  # bridge_priority_hex        = 32768
  # port_cost_mode             = "short" # one of: short, long
  # igmp_snooping              = true
  # igmp_querier               = false
  # igmp_fast_leave            = 0 # bit-packed port mask, bit 0 = port 1
  # igmp_version               = "v3" # one of: v2, v3
  # forward_reserved_multicast = false

  # These ARE supported on css106p:
  allow_from_ports      = 63 # bit-packed port mask, bit 0 = port 1
  allow_from_address    = "0.0.0.0"
  allow_from_prefix_len = 0
  allow_from_vlan       = 0 # 0 = any
}

# Singleton: device-wide SNMP settings. Fully supported on css106p.
resource "switchos_snmp" "test" {
  enabled      = false
  community    = "public"
  contact_info = "admin@example.com"
  location     = "server room"
}

# One entry of the VLAN table, keyed by vlan_id. members/igmp_snooping/
# learning/mirror/name/port_isolation aren't supported on every board -
# css106p supports NONE of them (confirmed live: its VLAN entries only
# have vid/prt(per-port array)/ivl on the wire, none of which this
# resource exposes yet), so vlan_id is the only settable field here.
resource "switchos_vlan" "test" {
  vlan_id = 10
  # igmp_snooping  = true      # not supported on css106p
  # members        = [1, 2]   # css610pi/css610g/css318g/css328p/css354 only
  # learning       = true     # css318g/css328p/css354 only
  # mirror         = false    # css318g/css328p/css354 only
  # name           = "vlan10" # css318g/css328p/css354 only
#   port_isolation = false    # css318g/css328p/css354 only
}

# Per-port link configuration, keyed by 1-based port number. `speed`
# is read-only (current negotiated speed). `name` isn't supported on
# css106p (its Link page has no per-port name field) - everything
# else here is.
resource "switchos_port" "test" {
  port             = 1
  enabled          = false
  auto_negotiation = true
  full_duplex      = true
  speed_control    = "10M" # board-specific set of valid speed strings, e.g. 10M/100M/1G/2.5G/5G/10G/40G
#   name = "uplink" # css610pi/css610g/css318g/css328p/css354 only
  # speed is computed-only, cannot be set
  vlan_mode       = "optional" # board-specific set of valid values, e.g. disabled/optional/enabled/strict
  vlan_receive    = "any"      # one of: any/tagged/untagged
  default_vlan_id = 1
  force_vlan_id   = false
  # isolation_allowed_ports = [2, 3] # Port Isolation: 1-based ports this port may forward received frames to
}
