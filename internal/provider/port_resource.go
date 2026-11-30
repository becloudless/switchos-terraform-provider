package provider

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	switchos "github.com/becloudless/switchos-client"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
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
	Port                  types.Int64  `tfsdk:"port"`
	Enabled               types.Bool   `tfsdk:"enabled"`
	AutoNegotiation       types.Bool   `tfsdk:"auto_negotiation"`
	FullDuplex            types.Bool   `tfsdk:"full_duplex"`
	SpeedControl          types.String `tfsdk:"speed_control"`
	Name                  types.String `tfsdk:"name"`
	Speed                 types.String `tfsdk:"speed"`
	VlanMode              types.String `tfsdk:"vlan_mode"`
	VlanReceive           types.String `tfsdk:"vlan_receive"`
	DefaultVlanId         types.Int64  `tfsdk:"default_vlan_id"`
	ForceVlanId           types.Bool   `tfsdk:"force_vlan_id"`
	IsolationAllowedPorts types.List   `tfsdk:"isolation_allowed_ports"`

	// PoE fields. Only supported on boards with PoE hardware
	// (css610pi/css328p/css354) - see switchos.Client.GetPoe. All
	// read back as null on boards without PoE hardware.
	PoeOut          types.String `tfsdk:"poe_out"`
	PoePriority     types.Int64  `tfsdk:"poe_priority"`
	PoeVoltageLevel types.String `tfsdk:"poe_voltage_level"`
	PoeLldpEnabled  types.Bool   `tfsdk:"poe_lldp_enabled"`
	PoeStatus       types.String `tfsdk:"poe_status"`
	PoeVoltage      types.Int64  `tfsdk:"poe_voltage"`
	PoeCurrent      types.Int64  `tfsdk:"poe_current"`
	PoePower        types.Int64  `tfsdk:"poe_power"`
	PoeLldpPower    types.Int64  `tfsdk:"poe_lldp_power"`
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
				MarkdownDescription: "Configured speed; valid values are board-specific (see the board's own openapi.json). One of: " + fmt.Sprint(toStrings(switchos.AllLinkSpeeds())) + " - but only a subset applies to any given board.",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.String{stringvalidator.OneOf(toStrings(switchos.AllLinkSpeeds())...)},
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
			"vlan_mode": schema.StringAttribute{
				MarkdownDescription: "VLAN Mode for this port; valid values are board-specific (Lite boards lack \"enabled\", see the board's own openapi.json). One of: " + fmt.Sprint(toStrings(switchos.AllVlanModes())) + " - but only a subset applies to any given board.",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.String{stringvalidator.OneOf(toStrings(switchos.AllVlanModes())...)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"default_vlan_id": schema.Int64Attribute{
				MarkdownDescription: "Default VLAN ID: the VLAN assigned to untagged ingress frames on this port (fwd.b's per-port VLAN settings).",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"force_vlan_id": schema.BoolAttribute{
				MarkdownDescription: "Force VLAN ID: when enabled, default_vlan_id is applied to all ingress frames on this port regardless of tag, not just untagged ones.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"vlan_receive": schema.StringAttribute{
				MarkdownDescription: "VLAN Receive: which frames this port accepts based on VLAN tag presence. One of: " + fmt.Sprint(toStrings(switchos.AllVlanReceiveModes())) + ".",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.String{stringvalidator.OneOf(toStrings(switchos.AllVlanReceiveModes())...)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"isolation_allowed_ports": schema.ListAttribute{
				ElementType:         types.Int64Type,
				MarkdownDescription: "Port Isolation: list of 1-based physical port numbers that frames received on this port are allowed to be forwarded to (fwd.b's \"Port Isolation\" tab). By default every other port is allowed (a port never needs to forward to itself).",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.List{listplanmodifier.UseStateForUnknown()},
			},
			"poe_out": schema.StringAttribute{
				MarkdownDescription: "PoE output enable mode. Only supported on boards with PoE hardware. One of: " + fmt.Sprint(toStrings(switchos.AllPoeOuts())) + ".",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.String{stringvalidator.OneOf(toStrings(switchos.AllPoeOuts())...)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"poe_priority": schema.Int64Attribute{
				MarkdownDescription: "Raw PoE priority code. Not a unified enum - the number of priority levels and their meaning differs by board; see that board's own openapi.json for the exact value table, if any.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"poe_voltage_level": schema.StringAttribute{
				MarkdownDescription: "PoE output voltage level. One of: " + fmt.Sprint(toStrings(switchos.AllPoeVoltageLevels())) + ".",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.String{stringvalidator.OneOf(toStrings(switchos.AllPoeVoltageLevels())...)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"poe_lldp_enabled": schema.BoolAttribute{
				MarkdownDescription: "Enable PoE power negotiation via LLDP. css610pi/css328p only.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"poe_status": schema.StringAttribute{
				MarkdownDescription: "Read-only PoE port status. One of: " + fmt.Sprint(toStrings(switchos.AllPoeStatuses())) + ".",
				Computed:            true,
			},
			"poe_voltage": schema.Int64Attribute{
				MarkdownDescription: "Read-only. Raw wire value, scale 10 (divide by 10 for volts).",
				Computed:            true,
			},
			"poe_current": schema.Int64Attribute{
				MarkdownDescription: "Read-only. Unit is mA.",
				Computed:            true,
			},
			"poe_power": schema.Int64Attribute{
				MarkdownDescription: "Read-only. Raw wire value, scale 10 (divide by 10 for watts).",
				Computed:            true,
			},
			"poe_lldp_power": schema.Int64Attribute{
				MarkdownDescription: "Read-only. Raw wire value, scale 10 (divide by 10 for watts allocated via LLDP negotiation). css610pi/css328p only.",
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

	requireValidEnumValue(resp, board, "speed_control", config.SpeedControl, switchos.ValidLinkSpeeds(board))
	requireMaxLength(resp, board, "name", config.Name, switchos.MaxNameLength(board))

	r.client.mu.Lock()
	fwd, err := r.client.client.GetForwarding(ctx)
	r.client.mu.Unlock()
	if err != nil {
		return
	}
	requireSupported(resp, board, "vlan_mode", config.VlanMode, fwd.VlanMode != nil)
	requireSupported(resp, board, "vlan_receive", config.VlanReceive, fwd.VlanReceive != nil)
	requireSupported(resp, board, "default_vlan_id", config.DefaultVlanId, fwd.DefaultVlanId != nil)
	requireSupported(resp, board, "force_vlan_id", config.ForceVlanId, fwd.ForceVlanId != nil)
	requireSupported(resp, board, "isolation_allowed_ports", config.IsolationAllowedPorts, fwd.PortIsolation != nil)

	requireValidEnumValue(resp, board, "vlan_mode", config.VlanMode, switchos.ValidVlanModes(board))

	idx := int(config.Port.ValueInt64()) - 1
	r.client.mu.Lock()
	poe, err := r.client.client.GetPoe(ctx)
	r.client.mu.Unlock()
	if err != nil && !errors.Is(err, switchos.ErrUnsupported) {
		return
	}
	port := poePortAt(poe, idx)
	requireSupported(resp, board, "poe_out", config.PoeOut, port != nil && port.Out != nil)
	requireSupported(resp, board, "poe_priority", config.PoePriority, port != nil && port.Priority != nil)
	requireSupported(resp, board, "poe_voltage_level", config.PoeVoltageLevel, port != nil && port.VoltageLevel != nil)
	requireSupported(resp, board, "poe_lldp_enabled", config.PoeLldpEnabled, poe != nil && poe.LldpEnabled != nil)
}

// portModelFromLink populates model (except Port, which the caller
// already knows) from index idx (0-based) of link. board selects
// which speed_control/speed code<->label table to use.
func portModelFromLink(model *portResourceModel, link *switchos.Link, idx int, board switchos.Board) {
	model.Enabled = boolPtrToValue(arrayGet(link.Enabled, idx))
	model.AutoNegotiation = boolPtrToValue(arrayGet(link.AutoNegotiation, idx))
	model.FullDuplex = boolPtrToValue(arrayGet(link.DuplexControl, idx))
	model.SpeedControl = stringEnumPtrToValue(arrayGet(link.SpeedControl, idx))
	model.Name = stringPtrToValue(arrayGet(link.Name, idx))
	model.Speed = stringEnumPtrToValue(arrayGet(link.Speed, idx))
}

// portModelFromForwarding populates the vlan_mode/vlan_receive/
// default_vlan_id/force_vlan_id/isolation_allowed_ports fields of
// model from index idx (0-based) of fwd.
func portModelFromForwarding(model *portResourceModel, fwd *switchos.Forwarding, idx int) {
	model.VlanMode = stringEnumPtrToValue(arrayGet(fwd.VlanMode, idx))
	model.VlanReceive = stringEnumPtrToValue(arrayGet(fwd.VlanReceive, idx))
	model.DefaultVlanId = int64PtrToValue(arrayGet(fwd.DefaultVlanId, idx))
	model.ForceVlanId = boolPtrToValue(arrayGet(fwd.ForceVlanId, idx))
	model.IsolationAllowedPorts = boolSlicePtrToPortNumbersValue(arrayGet(fwd.PortIsolation, idx))
}

// linkApplyPlan overlays known, non-null port-scoped fields from model
// onto link at index idx (0-based). board selects which speed_control
// code<->label table to use.
func linkApplyPlan(link *switchos.Link, idx int, model *portResourceModel, board switchos.Board) {
	if !model.Enabled.IsUnknown() && !model.Enabled.IsNull() {
		link.Enabled = arraySet(link.Enabled, idx, model.Enabled.ValueBool())
	}
	if !model.AutoNegotiation.IsUnknown() && !model.AutoNegotiation.IsNull() {
		link.AutoNegotiation = arraySet(link.AutoNegotiation, idx, model.AutoNegotiation.ValueBool())
	}
	if !model.FullDuplex.IsUnknown() && !model.FullDuplex.IsNull() {
		link.DuplexControl = arraySet(link.DuplexControl, idx, model.FullDuplex.ValueBool())
	}
	if !model.SpeedControl.IsUnknown() && !model.SpeedControl.IsNull() {
		if code := stringValueToEnumPtr[switchos.LinkSpeed](model.SpeedControl); code != nil {
			link.SpeedControl = arraySet(link.SpeedControl, idx, *code)
		}
	}
	if !model.Name.IsUnknown() && !model.Name.IsNull() {
		link.Name = arraySet(link.Name, idx, model.Name.ValueString())
	}
}

// forwardingApplyPlan overlays known, non-null vlan_mode/vlan_receive/
// default_vlan_id/force_vlan_id/isolation_allowed_ports fields from
// model onto fwd at index idx (0-based), growing fwd's slices as
// needed. numPorts (from switchos.PortCount(board)) sizes the
// per-port bool slice built from model.IsolationAllowedPorts' list of
// 1-based port numbers.
func forwardingApplyPlan(fwd *switchos.Forwarding, idx int, model *portResourceModel, numPorts int) {
	if !model.VlanMode.IsUnknown() && !model.VlanMode.IsNull() {
		if code := stringValueToEnumPtr[switchos.VlanMode](model.VlanMode); code != nil {
			fwd.VlanMode = arraySet(fwd.VlanMode, idx, *code)
		}
	}
	if !model.VlanReceive.IsUnknown() && !model.VlanReceive.IsNull() {
		if code := stringValueToEnumPtr[switchos.VlanReceive](model.VlanReceive); code != nil {
			fwd.VlanReceive = arraySet(fwd.VlanReceive, idx, *code)
		}
	}
	if !model.DefaultVlanId.IsUnknown() && !model.DefaultVlanId.IsNull() {
		fwd.DefaultVlanId = arraySet(fwd.DefaultVlanId, idx, model.DefaultVlanId.ValueInt64())
	}
	if !model.ForceVlanId.IsUnknown() && !model.ForceVlanId.IsNull() {
		fwd.ForceVlanId = arraySet(fwd.ForceVlanId, idx, model.ForceVlanId.ValueBool())
	}
	if !model.IsolationAllowedPorts.IsUnknown() && !model.IsolationAllowedPorts.IsNull() {
		if row := portNumbersValueToBoolSlice(model.IsolationAllowedPorts, numPorts); row != nil {
			fwd.PortIsolation = arraySet(fwd.PortIsolation, idx, *row)
		}
	}
}

// portModelFromPoe populates the poe_* fields of model from index idx
// (0-based) of poe. poe may be nil (this board has no PoE hardware at
// all - switchos.Client.GetPoe returned switchos.ErrUnsupported), in
// which case every poe_* field is left null.
func portModelFromPoe(model *portResourceModel, poe *switchos.Poe, idx int) {
	port := poePortAt(poe, idx)
	if port == nil {
		model.PoeOut = types.StringNull()
		model.PoePriority = types.Int64Null()
		model.PoeVoltageLevel = types.StringNull()
		model.PoeStatus = types.StringNull()
		model.PoeVoltage = types.Int64Null()
		model.PoeCurrent = types.Int64Null()
		model.PoePower = types.Int64Null()
		model.PoeLldpPower = types.Int64Null()
	} else {
		model.PoeOut = stringEnumPtrToValue(port.Out)
		model.PoePriority = int32PtrToValue(port.Priority)
		model.PoeVoltageLevel = stringEnumPtrToValue(port.VoltageLevel)
		model.PoeStatus = stringEnumPtrToValue(port.Status)
		model.PoeVoltage = int64PtrToValue(port.Voltage)
		model.PoeCurrent = int64PtrToValue(port.Current)
		model.PoePower = int64PtrToValue(port.Power)
		model.PoeLldpPower = int64PtrToValue(port.LldpPower)
	}
	if poe == nil {
		model.PoeLldpEnabled = types.BoolNull()
	} else {
		model.PoeLldpEnabled = boolPtrToValue(arrayGet(poe.LldpEnabled, idx))
	}
}

// poeApplyPlan overlays known, non-null poe_* fields from model onto
// poe at index idx (0-based), growing poe.Ports as needed. Callers
// must not invoke this (or PutPoe) when GetPoe returned
// switchos.ErrUnsupported (poe == nil) - see requireSupported checks
// in ModifyPlan.
func poeApplyPlan(poe *switchos.Poe, idx int, model *portResourceModel) {
	for len(poe.Ports) <= idx {
		poe.Ports = append(poe.Ports, switchos.PoePort{})
	}
	port := &poe.Ports[idx]
	if !model.PoeOut.IsUnknown() && !model.PoeOut.IsNull() {
		port.Out = stringValueToEnumPtr[switchos.PoeOut](model.PoeOut)
	}
	if !model.PoePriority.IsUnknown() && !model.PoePriority.IsNull() {
		port.Priority = int32ValueToPtr(model.PoePriority)
	}
	if !model.PoeVoltageLevel.IsUnknown() && !model.PoeVoltageLevel.IsNull() {
		port.VoltageLevel = stringValueToEnumPtr[switchos.PoeVoltageLevel](model.PoeVoltageLevel)
	}
	if !model.PoeLldpEnabled.IsUnknown() && !model.PoeLldpEnabled.IsNull() {
		poe.LldpEnabled = arraySet(poe.LldpEnabled, idx, model.PoeLldpEnabled.ValueBool())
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

	fwd, err := r.client.client.GetForwarding(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read VLAN forwarding configuration", err.Error())
		return
	}
	forwardingApplyPlan(fwd, idx, &model, switchos.PortCount(board))
	if err := r.client.client.PutForwarding(ctx, fwd); err != nil {
		resp.Diagnostics.AddError("Unable to configure VLAN forwarding", err.Error())
		return
	}

	poe, err := r.client.client.GetPoe(ctx)
	if err != nil && !errors.Is(err, switchos.ErrUnsupported) {
		resp.Diagnostics.AddError("Unable to read PoE configuration", err.Error())
		return
	}
	if poe != nil {
		poeApplyPlan(poe, idx, &model)
		if err := r.client.client.PutPoe(ctx, poe); err != nil {
			resp.Diagnostics.AddError("Unable to configure PoE", err.Error())
			return
		}
	}

	link, err = r.client.client.GetLink(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read back port configuration", err.Error())
		return
	}
	portModelFromLink(&model, link, idx, board)

	fwd, err = r.client.client.GetForwarding(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read back VLAN forwarding configuration", err.Error())
		return
	}
	portModelFromForwarding(&model, fwd, idx)

	poe, err = r.client.client.GetPoe(ctx)
	if err != nil && !errors.Is(err, switchos.ErrUnsupported) {
		resp.Diagnostics.AddError("Unable to read back PoE configuration", err.Error())
		return
	}
	portModelFromPoe(&model, poe, idx)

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

	r.client.mu.Lock()
	fwd, err := r.client.client.GetForwarding(ctx)
	r.client.mu.Unlock()
	if err != nil {
		resp.Diagnostics.AddError("Unable to read VLAN forwarding configuration", err.Error())
		return
	}
	portModelFromForwarding(&model, fwd, idx)

	r.client.mu.Lock()
	poe, err := r.client.client.GetPoe(ctx)
	r.client.mu.Unlock()
	if err != nil && !errors.Is(err, switchos.ErrUnsupported) {
		resp.Diagnostics.AddError("Unable to read PoE configuration", err.Error())
		return
	}
	portModelFromPoe(&model, poe, idx)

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

	fwd, err := r.client.client.GetForwarding(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read VLAN forwarding configuration", err.Error())
		return
	}
	forwardingApplyPlan(fwd, idx, &model, switchos.PortCount(board))
	if err := r.client.client.PutForwarding(ctx, fwd); err != nil {
		resp.Diagnostics.AddError("Unable to configure VLAN forwarding", err.Error())
		return
	}

	poe, err := r.client.client.GetPoe(ctx)
	if err != nil && !errors.Is(err, switchos.ErrUnsupported) {
		resp.Diagnostics.AddError("Unable to read PoE configuration", err.Error())
		return
	}
	if poe != nil {
		poeApplyPlan(poe, idx, &model)
		if err := r.client.client.PutPoe(ctx, poe); err != nil {
			resp.Diagnostics.AddError("Unable to configure PoE", err.Error())
			return
		}
	}

	link, err = r.client.client.GetLink(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read back port configuration", err.Error())
		return
	}
	portModelFromLink(&model, link, idx, board)

	fwd, err = r.client.client.GetForwarding(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read back VLAN forwarding configuration", err.Error())
		return
	}
	portModelFromForwarding(&model, fwd, idx)

	poe, err = r.client.client.GetPoe(ctx)
	if err != nil && !errors.Is(err, switchos.ErrUnsupported) {
		resp.Diagnostics.AddError("Unable to read back PoE configuration", err.Error())
		return
	}
	portModelFromPoe(&model, poe, idx)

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
