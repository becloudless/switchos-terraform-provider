package provider

import (
	"context"
	"fmt"
	"strconv"

	switchos "github.com/becloudless/switchos-client"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &portResource{}
var _ resource.ResourceWithImportState = &portResource{}
var _ resource.ResourceWithModifyPlan = &portResource{}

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
	SpeedControl    types.String `tfsdk:"speed_control"`
	Name            types.String `tfsdk:"name"`
	Speed           types.String `tfsdk:"speed"`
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
			"speed_control": schema.StringAttribute{
				MarkdownDescription: "Configured speed; valid values are board-specific (see the board's own openapi.json). One of: " + fmt.Sprint(allSpeedLabels()) + " - but only a subset applies to any given board.",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.String{stringvalidator.OneOf(allSpeedLabels()...)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Port name/label.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"speed": schema.StringAttribute{
				MarkdownDescription: "Read-only current negotiated speed; meaning is board-specific, see speed_control.",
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

// ModifyPlan rejects, with a clear attribute-scoped error, any field
// explicitly set in config that this device doesn't actually support
// (see switchos.Link's nil-field contract).
func (r *portResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || r.client == nil {
		return
	}

	var config portResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	r.client.mu.Lock()
	link, err := r.client.client.GetLink(ctx)
	r.client.mu.Unlock()
	if err != nil {
		return
	}
	board := r.client.client.Board()

	requireSupported(resp, board, "enabled", config.Enabled, link.Enabled != nil)
	requireSupported(resp, board, "auto_negotiation", config.AutoNegotiation, link.AutoNegotiation != nil)
	requireSupported(resp, board, "full_duplex", config.FullDuplex, link.DuplexControl != nil)
	requireSupported(resp, board, "speed_control", config.SpeedControl, link.SpeedControl != nil)
	requireSupported(resp, board, "name", config.Name, link.Name != nil)

	if entries, ok := speedEnumsByBoard[board]; ok {
		requireValidEnumValue(resp, board, "speed_control", config.SpeedControl, entries)
	}
}

// portModelFromLink populates model (except Port, which the caller
// already knows) from index idx (0-based) of link. board selects
// which speed_control/speed code<->label table to use.
func portModelFromLink(model *portResourceModel, link *switchos.Link, idx int, board switchos.Board) {
	model.Enabled = types.BoolValue(bitGet(link.Enabled, idx))
	model.AutoNegotiation = types.BoolValue(bitGet(link.AutoNegotiation, idx))
	model.FullDuplex = types.BoolValue(bitGet(link.DuplexControl, idx))
	model.SpeedControl = enumToStringValue(speedEnumsByBoard[board], arrayGetInt32(link.SpeedControl, idx))
	model.Name = stringPtrToValue(arrayGetString(link.Name, idx))
	model.Speed = enumToStringValue(speedEnumsByBoard[board], arrayGetInt32(link.Speed, idx))
}

// linkApplyPlan overlays known, non-null port-scoped fields from model
// onto link at index idx (0-based). board selects which speed_control
// code<->label table to use.
func linkApplyPlan(link *switchos.Link, idx int, model *portResourceModel, board switchos.Board) {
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
		if code := enumFromStringValue(speedEnumsByBoard[board], model.SpeedControl); code != nil {
			link.SpeedControl = arraySetInt32(link.SpeedControl, idx, *code)
		}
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

	board := r.client.client.Board()
	link, err := r.client.client.GetLink(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read port configuration", err.Error())
		return
	}
	linkApplyPlan(link, idx, &model, board)
	if err := r.client.client.PutLink(ctx, link); err != nil {
		resp.Diagnostics.AddError("Unable to configure port", err.Error())
		return
	}

	link, err = r.client.client.GetLink(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read back port configuration", err.Error())
		return
	}
	portModelFromLink(&model, link, idx, board)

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
	board := r.client.client.Board()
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
	portModelFromLink(&model, link, idx, board)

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

	board := r.client.client.Board()
	link, err := r.client.client.GetLink(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read port configuration", err.Error())
		return
	}
	linkApplyPlan(link, idx, &model, board)
	if err := r.client.client.PutLink(ctx, link); err != nil {
		resp.Diagnostics.AddError("Unable to configure port", err.Error())
		return
	}

	link, err = r.client.client.GetLink(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read back port configuration", err.Error())
		return
	}
	portModelFromLink(&model, link, idx, board)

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
