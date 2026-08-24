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

func int64PtrToBoolValue(p *int64) types.Bool {
	if p == nil {
		return types.BoolNull()
	}
	return types.BoolValue(*p != 0)
}

func boolValueToInt64Ptr(v types.Bool) *int64 {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	var n int64
	if v.ValueBool() {
		n = 1
	}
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

// -- bit-packed port mask helpers (bit 0 = port 1, LSB first) --

func bitGet(mask *int64, i int) bool {
	if mask == nil {
		return false
	}
	return (*mask>>uint(i))&1 != 0
}

func bitSet(mask *int64, i int, val bool) int64 {
	var m int64
	if mask != nil {
		m = *mask
	}
	if val {
		m |= 1 << uint(i)
	} else {
		m &^= 1 << uint(i)
	}
	return m
}

// -- per-port array helpers (0-based index) --

func arrayGetInt32(p *[]int32, i int) *int32 {
	if p == nil || i < 0 || i >= len(*p) {
		return nil
	}
	v := (*p)[i]
	return &v
}

// arraySetInt32 sets index i in *p to val, growing the slice with zero
// values if necessary, and returns the (possibly newly allocated) slice.
func arraySetInt32(p *[]int32, i int, val int32) *[]int32 {
	var s []int32
	if p != nil {
		s = *p
	}
	for len(s) <= i {
		s = append(s, 0)
	}
	s[i] = val
	return &s
}

func arrayGetString(p *[]string, i int) *string {
	if p == nil || i < 0 || i >= len(*p) {
		return nil
	}
	v := (*p)[i]
	return &v
}

func arraySetString(p *[]string, i int, val string) *[]string {
	var s []string
	if p != nil {
		s = *p
	}
	for len(s) <= i {
		s = append(s, "")
	}
	s[i] = val
	return &s
}

// arrayLen returns the length of the longest of the given slice
// pointers, treating nil as length 0.
func arrayLen(ps ...*[]int32) int {
	n := 0
	for _, p := range ps {
		if p != nil && len(*p) > n {
			n = len(*p)
		}
	}
	return n
}
