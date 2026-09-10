package provider

import (
	"context"
	"fmt"
	"strconv"

	switchos "github.com/becloudless/switchos-client"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &vlanResource{}
var _ resource.ResourceWithImportState = &vlanResource{}
var _ resource.ResourceWithModifyPlan = &vlanResource{}

// vlanResource manages one entry of the device's VLAN table. The
// underlying SwOS API replaces the entire table in one PUT, so
// Create/Update/Delete all read the full table, mutate only this
// entry, and write the full table back (serialized via apiClient.mu).
type vlanResource struct {
	client *apiClient
}

func NewVlanResource() resource.Resource {
	return &vlanResource{}
}

type vlanResourceModel struct {
	VlanId        types.Int64  `tfsdk:"vlan_id"`
	Members       types.List   `tfsdk:"members"`
	IgmpSnooping  types.Bool   `tfsdk:"igmp_snooping"`
	Learning      types.Bool   `tfsdk:"learning"`
	Mirror        types.Bool   `tfsdk:"mirror"`
	Name          types.String `tfsdk:"name"`
	PortIsolation types.Bool   `tfsdk:"port_isolation"`
}

func (r *vlanResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vlan"
}

func (r *vlanResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages one entry of the device's VLAN table. `members`/`igmp_snooping`/`learning`/`mirror`/`name`/`port_isolation` are not supported on every board (css106p in particular supports none of them - its VLAN entries only have `vid`, a per-port array `prt`, and `ivl`, none of which are exposed by this resource yet) - unsupported fields read back as null.",
		Attributes: map[string]schema.Attribute{
			"vlan_id": schema.Int64Attribute{
				MarkdownDescription: "VLAN ID. Must be unique across the table.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"members": schema.ListAttribute{
				ElementType:         types.Int64Type,
				MarkdownDescription: "List of 1-based physical port numbers that are members of this VLAN (e.g. `[1, 3, 4]`). Not supported on css106p.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.List{listplanmodifier.UseStateForUnknown()},
			},
			"igmp_snooping": schema.BoolAttribute{
				MarkdownDescription: "Enable IGMP snooping for this VLAN. Not supported on css106p (its VLAN entries have no `igmp` field at all).",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"learning": schema.BoolAttribute{
				MarkdownDescription: "Enable MAC learning for this VLAN. css318g/css328p/css354 only.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"mirror": schema.BoolAttribute{
				MarkdownDescription: "Enable port mirroring for this VLAN. css318g/css328p/css354 only.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "VLAN name. css318g/css328p/css354 only.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"port_isolation": schema.BoolAttribute{
				MarkdownDescription: "Enable port isolation for this VLAN. css318g/css328p/css354 only.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *vlanResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*apiClient)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *apiClient, got: %T", req.ProviderData))
		return
	}
	r.client = client
}

// ModifyPlan rejects, with a clear attribute-scoped error, a `name`
// longer than this device's firmware allows (see switchos.MaxNameLength).
// The device itself doesn't reject an overlong name, it silently
// truncates it, which - left unchecked - would otherwise only surface
// several layers away as a confusing "Provider produced inconsistent
// result after apply" error at apply time.
func (r *vlanResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || r.client == nil {
		return
	}

	var config vlanResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	board := r.client.client.Board()
	requireMaxLength(resp, board, "name", config.Name, switchos.MaxNameLength(board))
}

func vlanModelFromEntry(model *vlanResourceModel, e *switchos.VlanEntry) {
	model.VlanId = int64PtrToValue(e.VlanId)
	model.Members = boolSlicePtrToPortNumbersValue(e.Members)
	model.IgmpSnooping = boolPtrToValue(e.IgmpSnooping)
	model.Learning = boolPtrToValue(e.Learning)
	model.Mirror = boolPtrToValue(e.Mirror)
	model.Name = stringPtrToValue(e.Name)
	model.PortIsolation = boolPtrToValue(e.PortIsolation)
}

// vlanEntryApplyPlan overlays known, non-null fields from model onto e.
// numPorts (from switchos.PortCount(board)) sizes the per-port bool
// slice built from model.Members' list of 1-based port numbers.
func vlanEntryApplyPlan(e *switchos.VlanEntry, model *vlanResourceModel, numPorts int) {
	if !model.Members.IsUnknown() && !model.Members.IsNull() {
		e.Members = portNumbersValueToBoolSlice(model.Members, numPorts)
	}
	if !model.IgmpSnooping.IsUnknown() && !model.IgmpSnooping.IsNull() {
		e.IgmpSnooping = boolValueToPtr(model.IgmpSnooping)
	}
	if !model.Learning.IsUnknown() && !model.Learning.IsNull() {
		e.Learning = boolValueToPtr(model.Learning)
	}
	if !model.Mirror.IsUnknown() && !model.Mirror.IsNull() {
		e.Mirror = boolValueToPtr(model.Mirror)
	}
	if !model.Name.IsUnknown() && !model.Name.IsNull() {
		e.Name = stringValueToPtr(model.Name)
	}
	if !model.PortIsolation.IsUnknown() && !model.PortIsolation.IsNull() {
		e.PortIsolation = boolValueToPtr(model.PortIsolation)
	}
}

func findVlan(v switchos.Vlan, vlanID int64) int {
	for i := range v {
		if v[i].VlanId != nil && *v[i].VlanId == vlanID {
			return i
		}
	}
	return -1
}

func (r *vlanResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var model vlanResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}

	vlanID := model.VlanId.ValueInt64()

	r.client.mu.Lock()
	defer r.client.mu.Unlock()

	v, err := r.client.client.GetVlan(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read VLAN table", err.Error())
		return
	}

	if findVlan(v, vlanID) != -1 {
		resp.Diagnostics.AddError("VLAN already exists", fmt.Sprintf("VLAN %d already exists in the device's VLAN table", vlanID))
		return
	}

	entry := switchos.VlanEntry{VlanId: &vlanID}
	vlanEntryApplyPlan(&entry, &model, switchos.PortCount(r.client.client.Board()))
	v = append(v, entry)

	if err := r.client.client.PutVlan(ctx, v); err != nil {
		resp.Diagnostics.AddError("Unable to create VLAN", err.Error())
		return
	}

	v, err = r.client.client.GetVlan(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read back VLAN table", err.Error())
		return
	}
	idx := findVlan(v, vlanID)
	if idx == -1 {
		resp.Diagnostics.AddError("VLAN missing after create", fmt.Sprintf("VLAN %d was not found after creation", vlanID))
		return
	}
	vlanModelFromEntry(&model, &v[idx])

	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *vlanResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var model vlanResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}

	vlanID := model.VlanId.ValueInt64()

	r.client.mu.Lock()
	v, err := r.client.client.GetVlan(ctx)
	r.client.mu.Unlock()
	if err != nil {
		resp.Diagnostics.AddError("Unable to read VLAN table", err.Error())
		return
	}

	idx := findVlan(v, vlanID)
	if idx == -1 {
		resp.State.RemoveResource(ctx)
		return
	}
	vlanModelFromEntry(&model, &v[idx])

	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *vlanResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var model vlanResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}

	vlanID := model.VlanId.ValueInt64()

	r.client.mu.Lock()
	defer r.client.mu.Unlock()

	v, err := r.client.client.GetVlan(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read VLAN table", err.Error())
		return
	}

	idx := findVlan(v, vlanID)
	if idx == -1 {
		resp.Diagnostics.AddError("VLAN not found", fmt.Sprintf("VLAN %d was not found in the device's VLAN table", vlanID))
		return
	}
	vlanEntryApplyPlan(&v[idx], &model, switchos.PortCount(r.client.client.Board()))

	if err := r.client.client.PutVlan(ctx, v); err != nil {
		resp.Diagnostics.AddError("Unable to update VLAN", err.Error())
		return
	}

	v, err = r.client.client.GetVlan(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read back VLAN table", err.Error())
		return
	}
	idx = findVlan(v, vlanID)
	if idx == -1 {
		resp.Diagnostics.AddError("VLAN missing after update", fmt.Sprintf("VLAN %d was not found after update", vlanID))
		return
	}
	vlanModelFromEntry(&model, &v[idx])

	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *vlanResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var model vlanResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}

	vlanID := model.VlanId.ValueInt64()

	r.client.mu.Lock()
	defer r.client.mu.Unlock()

	v, err := r.client.client.GetVlan(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read VLAN table", err.Error())
		return
	}

	idx := findVlan(v, vlanID)
	if idx == -1 {
		// Already gone.
		return
	}
	v = append(v[:idx], v[idx+1:]...)

	if err := r.client.client.PutVlan(ctx, v); err != nil {
		resp.Diagnostics.AddError("Unable to delete VLAN", err.Error())
		return
	}
}

func (r *vlanResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("expected a numeric VLAN ID, got %q: %v", req.ID, err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vlan_id"), id)...)
}
