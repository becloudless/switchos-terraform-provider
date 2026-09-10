package provider

import (
	"fmt"
	"sync"

	switchos "github.com/becloudless/switchos-client"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// apiClient wraps the unified switchos client with a mutex. SwOS's own
// API is page-based: the Vlan and Link endpoints replace an entire
// table/array in a single PUT, so concurrent Terraform operations
// against the same device (e.g. two switchos_port resources applied in
// parallel) must be serialized around each read-modify-write sequence
// to avoid one write clobbering another's concurrent change.
type apiClient struct {
	mu     sync.Mutex
	client *switchos.Client
}

// isSet reports whether an attr.Value was explicitly given a known,
// non-null value in config/plan.
func isSet(v attr.Value) bool {
	return !v.IsNull() && !v.IsUnknown()
}

// requireSupported adds a plan-time, attribute-scoped error if attrName
// was explicitly set (isSet(configValue)) but supported is false.
//
// supported must come from a field on a value freshly read from the
// device (e.g. switchos.Sys/VlanEntry/Link) being non-nil - per those
// types' documented contract, a nil field there means this specific
// device's wire response doesn't include it, i.e. it's genuinely
// unsupported by this board/firmware (not just currently unset).
// Checking this at plan time turns what would otherwise be a generic,
// confusing "Provider produced inconsistent result after apply" error
// (PutX silently drops the field, then the post-write GetX reads back
// null) into a clear, actionable error before anything is written.
func requireSupported(resp *resource.ModifyPlanResponse, board switchos.Board, attrName string, configValue attr.Value, supported bool) {
	if !isSet(configValue) || supported {
		return
	}
	resp.Diagnostics.AddAttributeError(
		path.Root(attrName),
		"Field not supported by this device",
		fmt.Sprintf(
			"%q is set in the configuration, but this device (board %s) does not expose this field - its most recent response did not include it. Remove %q from the configuration for this device.",
			attrName, board, attrName,
		),
	)
}

// -- generic pointer <-> tfsdk value conversion helpers --

func int64PtrToValue(p *int64) types.Int64 {
	if p == nil {
		return types.Int64Null()
	}
	return types.Int64Value(*p)
}

func int64ValueToPtr(v types.Int64) *int64 {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	n := v.ValueInt64()
	return &n
}

func stringPtrToValue(p *string) types.String {
	if p == nil {
		return types.StringNull()
	}
	return types.StringValue(*p)
}

func stringValueToPtr(v types.String) *string {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	s := v.ValueString()
	return &s
}

func boolPtrToValue(p *bool) types.Bool {
	if p == nil {
		return types.BoolNull()
	}
	return types.BoolValue(*p)
}

func boolValueToPtr(v types.Bool) *bool {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	b := v.ValueBool()
	return &b
}

func int32PtrToValue(p *int32) types.Int64 {
	if p == nil {
		return types.Int64Null()
	}
	return types.Int64Value(int64(*p))
}

func int32ValueToPtr(v types.Int64) *int32 {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	n := int32(v.ValueInt64())
	return &n
}

// -- *[]bool (per-port flag array) <-> tfsdk.List(Int64Type) of 1-based port numbers conversion helpers --

// boolSlicePtrToPortNumbersValue converts a device-reported per-port
// membership bitmask (nil if the device doesn't support this field) to
// a tfsdk list of the 1-based port numbers whose bit is set, e.g.
// []bool{true, false, true} -> [1, 3].
func boolSlicePtrToPortNumbersValue(p *[]bool) types.List {
	if p == nil {
		return types.ListNull(types.Int64Type)
	}
	elems := make([]attr.Value, 0, len(*p))
	for i, b := range *p {
		if b {
			elems = append(elems, types.Int64Value(int64(i+1)))
		}
	}
	return types.ListValueMust(types.Int64Type, elems)
}

// portNumbersValueToBoolSlice converts a config/plan list of 1-based
// port numbers back into a *[]bool of length numPorts (index 0 = port
// 1). Returns nil if v is null/unknown (field left unset).
func portNumbersValueToBoolSlice(v types.List, numPorts int) *[]bool {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	out := make([]bool, numPorts)
	for _, e := range v.Elements() {
		i64, ok := e.(types.Int64)
		if !ok || i64.IsNull() || i64.IsUnknown() {
			continue
		}
		if port := int(i64.ValueInt64()); port >= 1 && port <= numPorts {
			out[port-1] = true
		}
	}
	return &out
}

// -- generic string-backed enum (switchos.AddressAcquisition, switchos.LinkSpeed, ...) <-> tfsdk value conversion helpers --

// stringEnumPtrToValue converts a device-reported enum value (nil if
// the device doesn't support this field) to its string representation.
func stringEnumPtrToValue[T ~string](p *T) types.String {
	if p == nil {
		return types.StringNull()
	}
	return types.StringValue(string(*p))
}

// stringValueToEnumPtr converts a config/plan string value back to an
// enum pointer. Returns nil if v is null/unknown (field left unset).
func stringValueToEnumPtr[T ~string](v types.String) *T {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	t := T(v.ValueString())
	return &t
}

// toStrings converts a slice of string-backed enum values (e.g. from
// switchos.AllAddressAcquisitions()) to plain strings, for use with
// stringvalidator.OneOf and in error messages.
func toStrings[T ~string](vs []T) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = string(v)
	}
	return out
}

// requireValidEnumValue adds a plan-time, attribute-scoped error if
// configValue is set to a value that isn't in valid (e.g. "40G" on a
// board whose speed_control only goes up to "1G"). An empty/nil valid
// slice means there's no known board-specific table, so validation is
// skipped (schema-level OneOf already covers the general case). Unlike
// requireSupported (which checks whether a FIELD exists at all on this
// device), this checks whether a specific VALUE is meaningful for this
// board once the field is known to exist.
func requireValidEnumValue[T ~string](resp *resource.ModifyPlanResponse, board switchos.Board, attrName string, configValue attr.Value, valid []T) {
	if len(valid) == 0 {
		return
	}
	sv, ok := configValue.(types.String)
	if !ok || !isSet(sv) {
		return
	}
	for _, e := range valid {
		if string(e) == sv.ValueString() {
			return
		}
	}
	resp.Diagnostics.AddAttributeError(
		path.Root(attrName),
		"Invalid value for this device",
		fmt.Sprintf(
			"%q is not a valid value of %q for this device (board %s). Valid values for this board: %v.",
			sv.ValueString(), attrName, board, toStrings(valid),
		),
	)
}

// requireMaxLength adds a plan-time, attribute-scoped error if
// configValue is a non-null/non-unknown string longer than maxLen
// bytes. The device itself doesn't reject an overlong name - it
// silently truncates it (see switchos.MaxNameLength) - so without this
// check the mismatch would otherwise only surface several layers away
// as a confusing "Provider produced inconsistent result after apply"
// error at apply time.
func requireMaxLength(resp *resource.ModifyPlanResponse, board switchos.Board, attrName string, configValue attr.Value, maxLen int) {
	sv, ok := configValue.(types.String)
	if !ok || !isSet(sv) {
		return
	}
	if n := len(sv.ValueString()); n > maxLen {
		resp.Diagnostics.AddAttributeError(
			path.Root(attrName),
			"Value too long for this device",
			fmt.Sprintf(
				"%q is %d bytes long, but %q on this device (board %s) allows at most %d bytes. The device would otherwise silently truncate it.",
				sv.ValueString(), n, attrName, board, maxLen,
			),
		)
	}
}

// -- per-port array helpers (0-based index) --

func arrayGet[T any](p *[]T, i int) *T {
	if p == nil || i < 0 || i >= len(*p) {
		return nil
	}
	v := (*p)[i]
	return &v
}

// arraySet sets index i in *p to val, growing the slice with zero
// values if necessary, and returns the (possibly newly allocated) slice.
func arraySet[T any](p *[]T, i int, val T) *[]T {
	var s []T
	if p != nil {
		s = *p
	}
	var zero T
	for len(s) <= i {
		s = append(s, zero)
	}
	s[i] = val
	return &s
}

// arrayLen returns the length of the longest of the given slice
// pointers, treating nil as length 0.
func arrayLen[T any](ps ...*[]T) int {
	n := 0
	for _, p := range ps {
		if p != nil && len(*p) > n {
			n = len(*p)
		}
	}
	return n
}

// poePortAt returns a pointer to poe.Ports[idx] if poe is non-nil (a
// nil poe means the board has no PoE hardware at all - see
// switchos.Client.GetPoe) and idx is in range, else nil.
func poePortAt(poe *switchos.Poe, idx int) *switchos.PoePort {
	if poe == nil || idx < 0 || idx >= len(poe.Ports) {
		return nil
	}
	return &poe.Ports[idx]
}
