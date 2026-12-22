package provider

import (
	"context"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jabbrwcky/terraform-provider-euronodes/internal/client"
)

// listSource is a data source that returns a table with one optional equality filter.
type listSource[API, TF any] struct {
	client *client.Client

	suffix      string // type name without "euronodes_"
	table       string
	filter      string // the attribute and column name
	list        string // name of the list attribute
	description string
	fields      map[string]schema.Attribute
	convert     func(API) TF
}

func (d *listSource[API, TF]) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.suffix
}

func (d *listSource[API, TF]) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: d.description,
		Attributes: map[string]schema.Attribute{
			d.filter: schema.StringAttribute{Optional: true, MarkdownDescription: "Return only entries with this `" + d.filter + "`."},
			d.list: schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The matching entries.",
				NestedObject:        schema.NestedAttributeObject{Attributes: d.fields},
			},
		},
	}
}

func (d *listSource[API, TF]) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	if c, ok := req.ProviderData.(*client.Client); ok {
		d.client = c
	}
}

func (d *listSource[API, TF]) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var filter types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(d.filter), &filter)...)
	if resp.Diagnostics.HasError() {
		return
	}
	q := url.Values{}
	if !filter.IsNull() {
		q.Set(d.filter, client.Eq(filter.ValueString()))
	}
	var rows []API
	if err := d.client.Get(ctx, d.table, q, &rows); err != nil {
		resp.Diagnostics.AddError("Cannot read "+d.table, err.Error())
		return
	}
	out := make([]TF, len(rows))
	for i, r := range rows {
		out[i] = d.convert(r)
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(d.filter), filter)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(d.list), out)...)
}

func computedString(desc string) schema.StringAttribute {
	return schema.StringAttribute{Computed: true, MarkdownDescription: desc}
}

func computedInt(desc string) schema.Int64Attribute {
	return schema.Int64Attribute{Computed: true, MarkdownDescription: desc}
}

func computedFloat(desc string) schema.Float64Attribute {
	return schema.Float64Attribute{Computed: true, MarkdownDescription: desc}
}

func computedBool(desc string) schema.BoolAttribute {
	return schema.BoolAttribute{Computed: true, MarkdownDescription: desc}
}

type apiPlan struct {
	Model        string  `json:"model"`
	Name         string  `json:"name"`
	Category     string  `json:"category"`
	Location     string  `json:"location"`
	Price        float64 `json:"price"`
	BillingCycle string  `json:"billing_cycle"`
	BaseCores    int64   `json:"base_cores"`
	BaseRAM      int64   `json:"base_ram"`
	BaseDisk     int64   `json:"base_disk"`
	IPPrice      float64 `json:"ip_price"`
}

type planModel struct {
	Model        string  `tfsdk:"model"`
	Name         string  `tfsdk:"name"`
	Category     string  `tfsdk:"category"`
	Location     string  `tfsdk:"location"`
	Price        float64 `tfsdk:"price"`
	BillingCycle string  `tfsdk:"billing_cycle"`
	BaseCores    int64   `tfsdk:"base_cores"`
	BaseRAM      int64   `tfsdk:"base_ram"`
	BaseDisk     int64   `tfsdk:"base_disk"`
	IPPrice      float64 `tfsdk:"ip_price"`
}

func newVMPlansDataSource() datasource.DataSource {
	return &listSource[apiPlan, planModel]{
		suffix: "vm_plans", table: "GetVMPrices", filter: "location", list: "plans",
		description: "VM plans and prices per location.",
		fields: map[string]schema.Attribute{
			"model":         computedString("Plan code, used as `plan` of `euronodes_vm`."),
			"name":          computedString("Plan name."),
			"category":      computedString("Plan family."),
			"location":      computedString("Location code, such as `PT`, `CZ` or `DE`."),
			"price":         computedFloat("Price in EUR per billing cycle."),
			"billing_cycle": computedString("The period of the price."),
			"base_cores":    computedInt("vCPU cores."),
			"base_ram":      computedInt("Memory in GB."),
			"base_disk":     computedInt("Disk in GB."),
			"ip_price":      computedFloat("Monthly price of a public IPv4 address in EUR."),
		},
		convert: func(p apiPlan) planModel { return planModel(p) },
	}
}

type apiTemplate struct {
	ID        int64  `json:"vmid"`
	Name      string `json:"tpl_name"`
	OSType    string `json:"os_type"`
	IsDefault bool   `json:"is_default"`
}

type templateModel struct {
	ID        int64  `tfsdk:"id"`
	Name      string `tfsdk:"name"`
	OSType    string `tfsdk:"os_type"`
	IsDefault bool   `tfsdk:"is_default"`
}

func newOSTemplatesDataSource() datasource.DataSource {
	return &listSource[apiTemplate, templateModel]{
		suffix: "os_templates", table: "NewOrderGetSystems", filter: "os_type", list: "templates",
		description: "Operating system templates.",
		fields: map[string]schema.Attribute{
			"id":         computedInt("Template id. It can change when Euronodes rebuilds the template."),
			"name":       computedString("Template name, used as `template` of `euronodes_vm`."),
			"os_type":    computedString("OS family."),
			"is_default": computedBool("First template of its family."),
		},
		convert: func(t apiTemplate) templateModel { return templateModel(t) },
	}
}

type apiProject struct {
	ID        string `json:"project"`
	Name      string `json:"name"`
	IsDefault bool   `json:"is_default"`
}

type projectEntry struct {
	ID        string `tfsdk:"id"`
	Name      string `tfsdk:"name"`
	IsDefault bool   `tfsdk:"is_default"`
}

func newProjectsDataSource() datasource.DataSource {
	return &listSource[apiProject, projectEntry]{
		suffix: "projects", table: "MyProjects", filter: "name", list: "projects",
		description: "Projects of the account.",
		fields: map[string]schema.Attribute{
			"id":         computedString("Project id."),
			"name":       computedString("Project name."),
			"is_default": computedBool("True for the default project."),
		},
		convert: func(p apiProject) projectEntry { return projectEntry(p) },
	}
}
