package provider

import (
	"context"
	"fmt"

	switchos "github.com/becloudless/switchos-client"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &snmpResource{}
var _ resource.ResourceWithImportState = &snmpResource{}

// snmpResource manages device-wide SNMP settings. Singleton, same
// caveats as sysResource (Delete is a no-op on the device).
type snmpResource struct {
	client *apiClient
}

func NewSnmpResource() resource.Resource {
	return &snmpResource{}
}

type snmpResourceModel struct {
	Id          types.String `tfsdk:"id"`
	Enabled     types.Bool   `tfsdk:"enabled"`
	Community   types.String `tfsdk:"community"`
	ContactInfo types.String `tfsdk:"contact_info"`
	Location    types.String `tfsdk:"location"`
}

func (r *snmpResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_snmp"
}

func (r *snmpResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages device-wide SNMP settings. This is a singleton resource: only declare one instance per device. Destroying this resource only removes it from Terraform state, it does not reset the device.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Fixed identifier (`snmp`).",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Enable SNMP.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"community": schema.StringAttribute{
				MarkdownDescription: "SNMP community string.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"contact_info": schema.StringAttribute{
				MarkdownDescription: "SNMP contact info.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"location": schema.StringAttribute{
				MarkdownDescription: "SNMP location.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *snmpResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func snmpModelFromSnmp(model *snmpResourceModel, s *switchos.Snmp) {
	model.Id = types.StringValue("snmp")
	model.Enabled = int64PtrToBoolValue(s.Enabled)
	model.Community = stringPtrToValue(s.Community)
	model.ContactInfo = stringPtrToValue(s.ContactInfo)
	model.Location = stringPtrToValue(s.Location)
}

func snmpApplyPlan(s *switchos.Snmp, model *snmpResourceModel) {
	if !model.Enabled.IsUnknown() && !model.Enabled.IsNull() {
		s.Enabled = boolValueToInt64Ptr(model.Enabled)
	}
	if !model.Community.IsUnknown() && !model.Community.IsNull() {
		s.Community = stringValueToPtr(model.Community)
	}
	if !model.ContactInfo.IsUnknown() && !model.ContactInfo.IsNull() {
		s.ContactInfo = stringValueToPtr(model.ContactInfo)
	}
	if !model.Location.IsUnknown() && !model.Location.IsNull() {
		s.Location = stringValueToPtr(model.Location)
	}
}

func (r *snmpResource) writeAndRead(ctx context.Context, model *snmpResourceModel) error {
	r.client.mu.Lock()
	defer r.client.mu.Unlock()

	s, err := r.client.client.GetSnmp(ctx)
	if err != nil {
		return err
	}
	snmpApplyPlan(s, model)
	if err := r.client.client.PutSnmp(ctx, s); err != nil {
		return err
	}
	s, err = r.client.client.GetSnmp(ctx)
	if err != nil {
		return err
	}
	snmpModelFromSnmp(model, s)
	return nil
}

func (r *snmpResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var model snmpResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.writeAndRead(ctx, &model); err != nil {
		resp.Diagnostics.AddError("Unable to configure Snmp", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *snmpResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	var model snmpResourceModel
	r.client.mu.Lock()
	s, err := r.client.client.GetSnmp(ctx)
	r.client.mu.Unlock()
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Snmp", err.Error())
		return
	}
	snmpModelFromSnmp(&model, s)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *snmpResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var model snmpResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.writeAndRead(ctx, &model); err != nil {
		resp.Diagnostics.AddError("Unable to configure Snmp", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *snmpResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
	// No-op: Snmp settings always exist on the device. Removing this
	// resource only forgets it in Terraform state.
}

func (r *snmpResource) ImportState(ctx context.Context, _ resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "snmp")...)
}
