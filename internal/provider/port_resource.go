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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &portResource{}
var _ resource.ResourceWithImportState = &portResource{}

// portResource manages the per-port link configuration of one physical
// port. The underlying SwOS API replaces the entire per-port
// bitmask/array in one PUT, so Create/Update/Delete all read the full
// Link page, mutate only this port's fields, and write the whole page
// back (serialized via apiClient.mu). Physical ports can't be created
// or deleted, so Create/Delete never add/remove anything on the device.
type portResource struct {
	client *apiClient
}

func NewPortResource() resource.Resource {
	return &portResource{}
}

type portResourceModel struct {
	Port            types.Int64  `tfsdk:"port"`
	Enabled         types.Bool   `tfsdk:"enabled"`
	AutoNegotiation types.Bool   `tfsdk:"auto_negotiation"`
	FullDuplex      types.Bool   `tfsdk:"full_duplex"`
	SpeedControl    types.Int64  `tfsdk:"speed_control"`
	Name            types.String `tfsdk:"name"`
	Speed           types.Int64  `tfsdk:"speed"`
}

func (r *portResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_port"
}

func (r *portResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the link configuration of one physical switch port. Physical ports always exist, so destroying this resource only removes it from Terraform state - it does not reset the port to any default.",
		Attributes: map[string]schema.Attribute{
			"port": schema.Int64Attribute{
				MarkdownDescription: "1-based port number.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Enable the port.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"auto_negotiation": schema.BoolAttribute{
				MarkdownDescription: "Enable auto-negotiation.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"full_duplex": schema.BoolAttribute{
				MarkdownDescription: "Enable full duplex.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"speed_control": schema.Int64Attribute{
				MarkdownDescription: "Raw wire enum for the configured speed; meaning is board-specific, see the board's own openapi.json.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Port name/label.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"speed": schema.Int64Attribute{
				MarkdownDescription: "Read-only raw wire enum for the current negotiated speed.",
				Computed:            true,
			},
		},
	}
}

func (r *portResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// portModelFromLink populates model (except Port, which the caller
// already knows) from index idx (0-based) of link.
func portModelFromLink(model *portResourceModel, link *switchos.Link, idx int) {
	model.Enabled = types.BoolValue(bitGet(link.Enabled, idx))
	model.AutoNegotiation = types.BoolValue(bitGet(link.AutoNegotiation, idx))
	model.FullDuplex = types.BoolValue(bitGet(link.DuplexControl, idx))
	model.SpeedControl = int32PtrToValue(arrayGetInt32(link.SpeedControl, idx))
	model.Name = stringPtrToValue(arrayGetString(link.Name, idx))
	model.Speed = int32PtrToValue(arrayGetInt32(link.Speed, idx))
}

// linkApplyPlan overlays known, non-null port-scoped fields from model
// onto link at index idx (0-based).
func linkApplyPlan(link *switchos.Link, idx int, model *portResourceModel) {
	if !model.Enabled.IsUnknown() && !model.Enabled.IsNull() {
		v := bitSet(link.Enabled, idx, model.Enabled.ValueBool())
		link.Enabled = &v
	}
	if !model.AutoNegotiation.IsUnknown() && !model.AutoNegotiation.IsNull() {
		v := bitSet(link.AutoNegotiation, idx, model.AutoNegotiation.ValueBool())
		link.AutoNegotiation = &v
	}
	if !model.FullDuplex.IsUnknown() && !model.FullDuplex.IsNull() {
		v := bitSet(link.DuplexControl, idx, model.FullDuplex.ValueBool())
		link.DuplexControl = &v
	}
	if !model.SpeedControl.IsUnknown() && !model.SpeedControl.IsNull() {
		link.SpeedControl = arraySetInt32(link.SpeedControl, idx, int32(model.SpeedControl.ValueInt64()))
	}
	if !model.Name.IsUnknown() && !model.Name.IsNull() {
		link.Name = arraySetString(link.Name, idx, model.Name.ValueString())
	}
}

func (r *portResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var model portResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}

	port := model.Port.ValueInt64()
	idx := int(port) - 1
	if idx < 0 {
		resp.Diagnostics.AddAttributeError(path.Root("port"), "Invalid port number", "port must be 1 or greater")
		return
	}

	r.client.mu.Lock()
	defer r.client.mu.Unlock()

	link, err := r.client.client.GetLink(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read port configuration", err.Error())
		return
	}
	linkApplyPlan(link, idx, &model)
	if err := r.client.client.PutLink(ctx, link); err != nil {
		resp.Diagnostics.AddError("Unable to configure port", err.Error())
		return
	}

	link, err = r.client.client.GetLink(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read back port configuration", err.Error())
		return
	}
	portModelFromLink(&model, link, idx)

	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *portResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var model portResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}

	idx := int(model.Port.ValueInt64()) - 1

	r.client.mu.Lock()
	link, err := r.client.client.GetLink(ctx)
	r.client.mu.Unlock()
	if err != nil {
		resp.Diagnostics.AddError("Unable to read port configuration", err.Error())
		return
	}

	if idx < 0 || idx >= arrayLen(link.SpeedControl, link.Speed) {
		resp.State.RemoveResource(ctx)
		return
	}
	portModelFromLink(&model, link, idx)

	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *portResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var model portResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}

	idx := int(model.Port.ValueInt64()) - 1

	r.client.mu.Lock()
	defer r.client.mu.Unlock()

	link, err := r.client.client.GetLink(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read port configuration", err.Error())
		return
	}
	linkApplyPlan(link, idx, &model)
	if err := r.client.client.PutLink(ctx, link); err != nil {
		resp.Diagnostics.AddError("Unable to configure port", err.Error())
		return
	}

	link, err = r.client.client.GetLink(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read back port configuration", err.Error())
		return
	}
	portModelFromLink(&model, link, idx)

	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *portResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
	// No-op: physical ports always exist. Removing this resource only
	// forgets it in Terraform state, it does not reset the port.
}

func (r *portResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("expected a numeric port number, got %q: %v", req.ID, err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("port"), id)...)
}
