package provider

import (
	"context"
	"fmt"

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

var _ resource.Resource = &sysResource{}
var _ resource.ResourceWithImportState = &sysResource{}
var _ resource.ResourceWithModifyPlan = &sysResource{}

// sysResource manages device-wide Sys settings. It's a singleton: the
// device always has exactly one Sys page, so this resource never
// creates/destroys anything on the device - Create/Delete just add/
// remove it from Terraform state (Delete does not reset any values).
type sysResource struct {
	client *apiClient
}

func NewSysResource() resource.Resource {
	return &sysResource{}
}

type sysResourceModel struct {
	Id           types.String `tfsdk:"id"`
	MacAddress   types.String `tfsdk:"mac_address"`
	SerialNumber types.String `tfsdk:"serial_number"`

	Identity                 types.String `tfsdk:"identity"`
	StaticIpAddress          types.String `tfsdk:"static_ip_address"`
	AddressAcquisition       types.String `tfsdk:"address_acquisition"`
	BridgePriorityHex        types.Int64  `tfsdk:"bridge_priority_hex"`
	PortCostMode             types.String `tfsdk:"port_cost_mode"`
	IgmpSnooping             types.Bool   `tfsdk:"igmp_snooping"`
	IgmpQuerier              types.Bool   `tfsdk:"igmp_querier"`
	IgmpFastLeave            types.Int64  `tfsdk:"igmp_fast_leave"`
	IgmpVersion              types.String `tfsdk:"igmp_version"`
	ForwardReservedMulticast types.Bool   `tfsdk:"forward_reserved_multicast"`
	AllowFromPorts           types.Int64  `tfsdk:"allow_from_ports"`
	AllowFromAddress         types.String `tfsdk:"allow_from_address"`
	AllowFromPrefixLen       types.Int64  `tfsdk:"allow_from_prefix_len"`
	AllowFromVlan            types.Int64  `tfsdk:"allow_from_vlan"`
}

func (r *sysResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sys"
}

func (r *sysResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages device-wide settings (identity, IP acquisition, bridge/STP, IGMP, management access). This is a singleton resource: only declare one instance per device. Fields not exposed here are left untouched. Destroying this resource only removes it from Terraform state, it does not reset the device.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Fixed identifier (`sys`).",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"mac_address": schema.StringAttribute{
				MarkdownDescription: "Device base MAC address (read-only).",
				Computed:            true,
			},
			"serial_number": schema.StringAttribute{
				MarkdownDescription: "Device serial number (read-only).",
				Computed:            true,
			},
			"identity": schema.StringAttribute{
				MarkdownDescription: "Device identity/name.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"static_ip_address": schema.StringAttribute{
				MarkdownDescription: "Static IPv4 address (used when address_acquisition selects static addressing).",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"address_acquisition": schema.StringAttribute{
				MarkdownDescription: "IP address acquisition mode. One of: " + fmt.Sprint(toStrings(switchos.AllAddressAcquisitions())) + ".",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.String{stringvalidator.OneOf(toStrings(switchos.AllAddressAcquisitions())...)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"bridge_priority_hex": schema.Int64Attribute{
				MarkdownDescription: "Bridge priority, hex-encoded raw wire value.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"port_cost_mode": schema.StringAttribute{
				MarkdownDescription: "STP port cost calculation mode. One of: " + fmt.Sprint(toStrings(switchos.AllPortCostModes())) + ".",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.String{stringvalidator.OneOf(toStrings(switchos.AllPortCostModes())...)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"igmp_snooping": schema.BoolAttribute{
				MarkdownDescription: "Enable IGMP snooping.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"igmp_querier": schema.BoolAttribute{
				MarkdownDescription: "Enable IGMP querier.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"igmp_fast_leave": schema.Int64Attribute{
				MarkdownDescription: "IGMP fast-leave, bit-packed port mask (bit 0 = port 1).",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"igmp_version": schema.StringAttribute{
				MarkdownDescription: "IGMP version. One of: " + fmt.Sprint(toStrings(switchos.AllIgmpVersions())) + ".",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.String{stringvalidator.OneOf(toStrings(switchos.AllIgmpVersions())...)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"forward_reserved_multicast": schema.BoolAttribute{
				MarkdownDescription: "Forward reserved multicast addresses.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"allow_from_ports": schema.Int64Attribute{
				MarkdownDescription: "Management access allow-list, bit-packed port mask (bit 0 = port 1).",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"allow_from_address": schema.StringAttribute{
				MarkdownDescription: "Management access allow-list network address.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"allow_from_prefix_len": schema.Int64Attribute{
				MarkdownDescription: "Management access allow-list network prefix length.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"allow_from_vlan": schema.Int64Attribute{
				MarkdownDescription: "Management access allow-list VLAN ID (0 = any).",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *sysResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
// explicitly set in config that the connected device doesn't actually
// support (see switchos.Sys's nil-field contract). Without this,
// PutSys would silently drop the field and the post-write read-back
// would trip Terraform's generic "Provider produced inconsistent
// result after apply" error instead.
func (r *sysResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || r.client == nil {
		return
	}

	var config sysResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	r.client.mu.Lock()
	s, err := r.client.client.GetSys(ctx)
	r.client.mu.Unlock()
	if err != nil {
		// Don't fail plan on a transient read error - Create/Update
		// will surface it clearly if it persists.
		return
	}
	board := r.client.client.Board()

	requireSupported(resp, board, "static_ip_address", config.StaticIpAddress, s.StaticIpAddress != nil)
	requireSupported(resp, board, "address_acquisition", config.AddressAcquisition, s.AddressAcquisition != nil)
	requireSupported(resp, board, "bridge_priority_hex", config.BridgePriorityHex, s.BridgePriorityHex != nil)
	requireSupported(resp, board, "port_cost_mode", config.PortCostMode, s.PortCostMode != nil)
	requireSupported(resp, board, "igmp_snooping", config.IgmpSnooping, s.IgmpSnooping != nil)
	requireSupported(resp, board, "igmp_querier", config.IgmpQuerier, s.IgmpQuerier != nil)
	requireSupported(resp, board, "igmp_fast_leave", config.IgmpFastLeave, s.IgmpFastLeave != nil)
	requireSupported(resp, board, "igmp_version", config.IgmpVersion, s.IgmpVersion != nil)
	requireSupported(resp, board, "forward_reserved_multicast", config.ForwardReservedMulticast, s.ForwardReservedMulticast != nil)
	requireSupported(resp, board, "allow_from_ports", config.AllowFromPorts, s.AllowFromPorts != nil)
	requireSupported(resp, board, "allow_from_address", config.AllowFromAddress, s.AllowFromAddress != nil)
	requireSupported(resp, board, "allow_from_prefix_len", config.AllowFromPrefixLen, s.AllowFromPrefixLen != nil)
	requireSupported(resp, board, "allow_from_vlan", config.AllowFromVlan, s.AllowFromVlan != nil)
}

func sysModelFromSys(model *sysResourceModel, s *switchos.Sys) {
	model.Id = types.StringValue("sys")
	model.MacAddress = stringPtrToValue(s.MacAddress)
	model.SerialNumber = stringPtrToValue(s.SerialNumber)
	model.Identity = stringPtrToValue(s.Identity)
	model.StaticIpAddress = stringPtrToValue(s.StaticIpAddress)
	model.AddressAcquisition = stringEnumPtrToValue(s.AddressAcquisition)
	model.BridgePriorityHex = int64PtrToValue(s.BridgePriorityHex)
	model.PortCostMode = stringEnumPtrToValue(s.PortCostMode)
	model.IgmpSnooping = int64PtrToBoolValue(s.IgmpSnooping)
	model.IgmpQuerier = int64PtrToBoolValue(s.IgmpQuerier)
	model.IgmpFastLeave = int64PtrToValue(s.IgmpFastLeave)
	model.IgmpVersion = stringEnumPtrToValue(s.IgmpVersion)
	model.ForwardReservedMulticast = int64PtrToBoolValue(s.ForwardReservedMulticast)
	model.AllowFromPorts = int64PtrToValue(s.AllowFromPorts)
	model.AllowFromAddress = stringPtrToValue(s.AllowFromAddress)
	model.AllowFromPrefixLen = int64PtrToValue(s.AllowFromPrefixLen)
	model.AllowFromVlan = int64PtrToValue(s.AllowFromVlan)
}

// applyPlan overlays known, non-null fields from the plan onto s.
func sysApplyPlan(s *switchos.Sys, model *sysResourceModel) {
	if !model.Identity.IsUnknown() && !model.Identity.IsNull() {
		s.Identity = stringValueToPtr(model.Identity)
	}
	if !model.StaticIpAddress.IsUnknown() && !model.StaticIpAddress.IsNull() {
		s.StaticIpAddress = stringValueToPtr(model.StaticIpAddress)
	}
	if !model.AddressAcquisition.IsUnknown() && !model.AddressAcquisition.IsNull() {
		s.AddressAcquisition = stringValueToEnumPtr[switchos.AddressAcquisition](model.AddressAcquisition)
	}
	if !model.BridgePriorityHex.IsUnknown() && !model.BridgePriorityHex.IsNull() {
		s.BridgePriorityHex = int64ValueToPtr(model.BridgePriorityHex)
	}
	if !model.PortCostMode.IsUnknown() && !model.PortCostMode.IsNull() {
		s.PortCostMode = stringValueToEnumPtr[switchos.PortCostMode](model.PortCostMode)
	}
	if !model.IgmpSnooping.IsUnknown() && !model.IgmpSnooping.IsNull() {
		s.IgmpSnooping = boolValueToInt64Ptr(model.IgmpSnooping)
	}
	if !model.IgmpQuerier.IsUnknown() && !model.IgmpQuerier.IsNull() {
		s.IgmpQuerier = boolValueToInt64Ptr(model.IgmpQuerier)
	}
	if !model.IgmpFastLeave.IsUnknown() && !model.IgmpFastLeave.IsNull() {
		s.IgmpFastLeave = int64ValueToPtr(model.IgmpFastLeave)
	}
	if !model.IgmpVersion.IsUnknown() && !model.IgmpVersion.IsNull() {
		s.IgmpVersion = stringValueToEnumPtr[switchos.IgmpVersion](model.IgmpVersion)
	}
	if !model.ForwardReservedMulticast.IsUnknown() && !model.ForwardReservedMulticast.IsNull() {
		s.ForwardReservedMulticast = boolValueToInt64Ptr(model.ForwardReservedMulticast)
	}
	if !model.AllowFromPorts.IsUnknown() && !model.AllowFromPorts.IsNull() {
		s.AllowFromPorts = int64ValueToPtr(model.AllowFromPorts)
	}
	if !model.AllowFromAddress.IsUnknown() && !model.AllowFromAddress.IsNull() {
		s.AllowFromAddress = stringValueToPtr(model.AllowFromAddress)
	}
	if !model.AllowFromPrefixLen.IsUnknown() && !model.AllowFromPrefixLen.IsNull() {
		s.AllowFromPrefixLen = int64ValueToPtr(model.AllowFromPrefixLen)
	}
	if !model.AllowFromVlan.IsUnknown() && !model.AllowFromVlan.IsNull() {
		s.AllowFromVlan = int64ValueToPtr(model.AllowFromVlan)
	}
}

func (r *sysResource) writeAndRead(ctx context.Context, model *sysResourceModel) error {
	r.client.mu.Lock()
	defer r.client.mu.Unlock()

	s, err := r.client.client.GetSys(ctx)
	if err != nil {
		return err
	}
	sysApplyPlan(s, model)
	if err := r.client.client.PutSys(ctx, s); err != nil {
		return err
	}
	s, err = r.client.client.GetSys(ctx)
	if err != nil {
		return err
	}
	sysModelFromSys(model, s)
	return nil
}

func (r *sysResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var model sysResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.writeAndRead(ctx, &model); err != nil {
		resp.Diagnostics.AddError("Unable to configure Sys", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *sysResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	var model sysResourceModel
	r.client.mu.Lock()
	s, err := r.client.client.GetSys(ctx)
	r.client.mu.Unlock()
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Sys", err.Error())
		return
	}
	sysModelFromSys(&model, s)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *sysResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var model sysResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.writeAndRead(ctx, &model); err != nil {
		resp.Diagnostics.AddError("Unable to configure Sys", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *sysResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
	// No-op: Sys always exists on the device. Removing this resource
	// only forgets it in Terraform state.
}

func (r *sysResource) ImportState(ctx context.Context, _ resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "sys")...)
}
