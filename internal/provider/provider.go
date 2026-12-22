// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"os"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jabbrwcky/terraform-provider-euronodes/internal/client"
)

// pollInterval is a variable so that tests can shorten it.
var pollInterval = 5 * time.Second

var _ provider.Provider = &euronodesProvider{}

type euronodesProvider struct {
	// version is "dev" for local builds and "test" in tests.
	version string
}

type providerModel struct {
	APIKey   types.String `tfsdk:"api_key"`
	Endpoint types.String `tfsdk:"endpoint"`
}

// New returns the provider factory.
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &euronodesProvider{version: version} }
}

func (p *euronodesProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "euronodes"
	resp.Version = p.version
}

func (p *euronodesProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manage [Euronodes](https://kb.euronodes.com/api/) infrastructure. The Euronodes API is in beta.",
		Attributes: map[string]schema.Attribute{
			"api_key": schema.StringAttribute{
				MarkdownDescription: "Euronodes API key. Defaults to the `EURONODES_API_KEY` environment variable.",
				Optional:            true,
				Sensitive:           true,
			},
			"endpoint": schema.StringAttribute{
				MarkdownDescription: "API base URL. Defaults to `" + client.DefaultEndpoint + "`.",
				Optional:            true,
			},
		},
	}
}

func (p *euronodesProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var data providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	for name, v := range map[string]types.String{"api_key": data.APIKey, "endpoint": data.Endpoint} {
		if v.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Unknown "+name,
				"The value must be known when the provider is configured.")
		}
	}
	key := data.APIKey.ValueString()
	if key == "" {
		key = os.Getenv("EURONODES_API_KEY")
	}
	if key == "" && !data.APIKey.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("api_key"), "Missing API key",
			"Set api_key or the EURONODES_API_KEY environment variable.")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	c := client.New(data.Endpoint.ValueString(), key, "terraform-provider-euronodes/"+p.version)
	c.PollInterval = pollInterval
	resp.DataSourceData = c
	resp.ResourceData = c
}

func (p *euronodesProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		newProjectResource,
		newSSHKeyResource,
		newRecipeResource,
		newVLANResource,
		newVMResource,
	}
}

func (p *euronodesProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		newVMPlansDataSource,
		newOSTemplatesDataSource,
		newProjectsDataSource,
	}
}
