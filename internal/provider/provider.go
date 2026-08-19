// Package provider implements the Terraform provider for MikroTik SwOS
// switches (CSS106, CSS318, CSS328, CSS354, CSS610 families), backed by
// the unified github.com/becloudless/switchos-client Go client.
package provider

import (
	"context"
	"fmt"

	switchos "github.com/becloudless/switchos-client"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ provider.Provider = &switchosProvider{}

type switchosProvider struct {
	version string
}

// New is a helper function to simplify provider server and testing implementation.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &switchosProvider{version: version}
	}
}

type switchosProviderModel struct {
	Host     types.String `tfsdk:"host"`
	Username types.String `tfsdk:"username"`
	Password types.String `tfsdk:"password"`
}

func (p *switchosProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "switchos"
	resp.Version = p.version
}

func (p *switchosProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages MikroTik SwOS switches (CSS106, CSS318, CSS328, CSS354, CSS610 families) through a single unified API that auto-detects the connected board. See https://github.com/becloudless/switchos-client for details of which fields each board supports.",
		Attributes: map[string]schema.Attribute{
			"host": schema.StringAttribute{
				MarkdownDescription: "Device address or hostname, without scheme (e.g. `192.168.88.1`).",
				Required:            true,
			},
			"username": schema.StringAttribute{
				MarkdownDescription: "HTTP Digest authentication username.",
				Required:            true,
			},
			"password": schema.StringAttribute{
				MarkdownDescription: "HTTP Digest authentication password.",
				Required:            true,
				Sensitive:           true,
			},
		},
	}
}

func (p *switchosProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config switchosProviderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if config.Host.IsUnknown() || config.Host.IsNull() || config.Host.ValueString() == "" {
		resp.Diagnostics.AddError("Missing host", `The provider's "host" attribute must be set.`)
	}
	if config.Username.IsUnknown() || config.Username.IsNull() {
		resp.Diagnostics.AddError("Missing username", `The provider's "username" attribute must be set.`)
	}
	if config.Password.IsUnknown() || config.Password.IsNull() {
		resp.Diagnostics.AddError("Missing password", `The provider's "password" attribute must be set.`)
	}
	if resp.Diagnostics.HasError() {
		return
	}

	c, err := switchos.Dial(ctx, "http://"+config.Host.ValueString(), config.Username.ValueString(), config.Password.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Unable to connect to device", fmt.Sprintf("switchos.Dial(%q): %v", config.Host.ValueString(), err))
		return
	}

	api := &apiClient{client: c}
	resp.ResourceData = api
	resp.DataSourceData = api
}

func (p *switchosProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return nil
}

func (p *switchosProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewSysResource,
		NewSnmpResource,
		NewVlanResource,
		NewPortResource,
	}
}
