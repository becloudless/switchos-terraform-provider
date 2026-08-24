package provider

import (
	"fmt"
	"sort"

	switchos "github.com/becloudless/switchos-client"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// This file replaces raw wire-integer "enum" fields (documented in the
// switchos-client Sys/Link struct comments as e.g. "enum: 0=v2, 1=v3")
// with human-readable strings in the Terraform schema, validated
// against the set of labels actually meaningful for the field.
//
// Two kinds of enums are handled:
//   - uniform enums (address_acquisition, port_cost_mode, igmp_version):
//     the wire code <-> meaning mapping is the same on every board, so
//     the valid set is known statically and enforced with a plain
//     schema-level stringvalidator.OneOf.
//   - board-varying enums (port speed_control/speed): the wire code <->
//     meaning mapping genuinely differs per board (confirmed by
//     comparing each board's generated client - e.g. code 4 means
//     "200M" on css610pi but "5G" on css318g). A schema-level OneOf
//     only catches typos against the union of all boards' labels;
//     internal/provider/port_resource.go's ModifyPlan additionally
//     checks the chosen label is valid for the SPECIFIC connected
//     board, since that can't be known statically.

// enumEntry is one wire-code/label pair for a uniform enum.
type enumEntry struct {
	Code  int32
	Label string
}

var addressAcquisitionEnum = []enumEntry{
	{0, "dhcp_with_fallback"},
	{1, "static"},
	{2, "dhcp_only"},
}

var portCostModeEnum = []enumEntry{
	{0, "short"},
	{1, "long"},
}

var igmpVersionEnum = []enumEntry{
	{0, "v2"},
	{1, "v3"},
}

// enumLabels returns just the labels of entries, in declared order -
// suitable for stringvalidator.OneOf and for error messages.
func enumLabels(entries []enumEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Label
	}
	return out
}

// enumToStringValue converts a wire code (nil if the device doesn't
// support this field) to its label. An unrecognized code round-trips
// as its decimal string rather than being silently dropped, so reads
// never fail even if the device sends a code this provider doesn't
// know about yet.
func enumToStringValue(entries []enumEntry, p *int32) types.String {
	if p == nil {
		return types.StringNull()
	}
	for _, e := range entries {
		if e.Code == *p {
			return types.StringValue(e.Label)
		}
	}
	return types.StringValue(fmt.Sprintf("unknown(%d)", *p))
}

// enumFromStringValue converts a label back to its wire code. Returns
// nil if v is null/unknown (field left unset). If v holds a label not
// present in entries, returns nil - schema-level validation (OneOf)
// should have already rejected that at plan time, so this is a
// defensive fallback, not the primary validation path.
func enumFromStringValue(entries []enumEntry, v types.String) *int32 {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	for _, e := range entries {
		if e.Label == v.ValueString() {
			code := e.Code
			return &code
		}
	}
	return nil
}

// -- port speed_control / speed: board-varying enum --

// speedEnumsByBoard holds each board's actual code<->label table,
// confirmed from that board's generated client (boards/<board>'s
// SpeedControl/Speed field comments - "Values: 0=..., 1=..., ...").
// Labels are normalized to a consistent style across boards
// (e.g. css106p's "1000" is presented as "1G" to match the other
// boards' code 2), but the underlying wire codes below are exactly
// what each board expects/reports - only the string labels are
// normalized, not the numbers.
var speedEnumsByBoard = map[switchos.Board][]enumEntry{
	switchos.BoardCSS106P: {
		{0, "10M"}, {1, "100M"}, {2, "1G"},
	},
	switchos.BoardCSS610PI: {
		{0, "10M"}, {1, "100M"}, {2, "1G"}, {3, "10G"}, {4, "200M"}, {5, "2.5G"}, {6, "5G"},
	},
	switchos.BoardCSS610G: {
		{0, "10M"}, {1, "100M"}, {2, "1G"}, {3, "10G"}, {4, "200M"}, {5, "2.5G"}, {6, "5G"},
	},
	switchos.BoardCSS318G: {
		{0, "10M"}, {1, "100M"}, {2, "1G"}, {3, "10G"}, {4, "5G"}, {5, "2.5G"}, {6, "40G"},
	},
	switchos.BoardCSS328P: {
		{0, "10M"}, {1, "100M"}, {2, "1G"}, {3, "10G"}, {4, "5G"}, {5, "2.5G"}, {6, "40G"},
	},
	switchos.BoardCSS354: {
		{0, "10M"}, {1, "100M"}, {2, "1G"}, {3, "10G"}, {4, "5G"}, {5, "2.5G"}, {6, "40G"},
	},
}

// allSpeedLabels returns the deduplicated union of every board's speed
// labels, sorted, for use in a schema-level stringvalidator.OneOf (a
// first line of defense against typos - board-specific validity is
// separately enforced in portResource.ModifyPlan, since that depends
// on which device is actually connected).
func allSpeedLabels() []string {
	seen := map[string]bool{}
	var out []string
	for _, entries := range speedEnumsByBoard {
		for _, e := range entries {
			if !seen[e.Label] {
				seen[e.Label] = true
				out = append(out, e.Label)
			}
		}
	}
	sort.Strings(out)
	return out
}

// requireValidEnumValue adds a plan-time, attribute-scoped error if
// configValue is set to a label that isn't valid for the given board's
// enum table (e.g. "40G" on a board whose speed_control only goes up
// to "1G"). Unlike requireSupported (which checks whether a FIELD
// exists at all on this device), this checks whether a specific VALUE
// is meaningful for this board once the field is known to exist.
func requireValidEnumValue(resp *resource.ModifyPlanResponse, board switchos.Board, attrName string, configValue attr.Value, entries []enumEntry) {
	sv, ok := configValue.(types.String)
	if !ok || !isSet(sv) {
		return
	}
	for _, e := range entries {
		if e.Label == sv.ValueString() {
			return
		}
	}
	resp.Diagnostics.AddAttributeError(
		path.Root(attrName),
		"Invalid value for this device",
		fmt.Sprintf(
			"%q is not a valid value of %q for this device (board %s). Valid values for this board: %v.",
			sv.ValueString(), attrName, board, enumLabels(entries),
		),
	)
}
