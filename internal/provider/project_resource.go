package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jabbrwcky/terraform-provider-euronodes/internal/client"
)

var (
	_ resource.ResourceWithImportState    = &projectResource{}
	_ resource.ResourceWithValidateConfig = &projectResource{}

	projectName = regexp.MustCompile(`^[A-Z0-9.,-]{1,15}$`)
)

// withClient gives a resource the client from the provider.
type withClient struct{ client *client.Client }

func (r *withClient) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if c, ok := req.ProviderData.(*client.Client); ok {
		r.client = c
	}
}

type projectResource struct{ withClient }

type projectModel struct {
	ID        types.String `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	IsDefault types.Bool   `tfsdk:"is_default"`
}

func newProjectResource() resource.Resource { return &projectResource{} }

func (r *projectResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project"
}

func (r *projectResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A project groups VMs and SSH keys. When it is deleted, its contents move to the default project.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Project id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{Required: true,
				MarkdownDescription: "1 to 15 characters: uppercase letters, digits, `-`, `.` or `,`."},
			"is_default": schema.BoolAttribute{Computed: true, MarkdownDescription: "True for the default project.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}},
		},
	}
}

func (r *projectResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var name types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("name"), &name)...)
	if !name.IsNull() && !name.IsUnknown() && !projectName.MatchString(name.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid project name",
			"Use 1 to 15 characters: UPPERCASE letters, digits, -, . or ,.")
	}
}

func (r *projectResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan projectModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := plan.Name.ValueString()
	found, err := getOne[apiProject](ctx, r.client, "MyProjects", "name", name)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read projects", err.Error())
		return
	}
	// MyProjectCreate reports success for an existing name, which would adopt that project.
	if found != nil {
		resp.Diagnostics.AddError("Project already exists",
			fmt.Sprintf("A project named %s already exists. To manage it, import it with id %s.", name, found.ID))
		return
	}
	if err := r.client.RPC(ctx, "MyProjectCreate", map[string]any{"p_name": name}, nil); err != nil {
		resp.Diagnostics.AddError("Cannot create project", err.Error())
		return
	}
	err = waitFor(ctx, r.client, func(ctx context.Context) (bool, error) {
		found, err = getOne[apiProject](ctx, r.client, "MyProjects", "name", name)
		return found != nil, err
	})
	if err != nil {
		resp.Diagnostics.AddError("Project was not listed after its creation", err.Error())
		return
	}
	plan.ID = types.StringValue(found.ID)
	plan.IsDefault = types.BoolValue(found.IsDefault)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *projectResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state projectModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, err := getOne[apiProject](ctx, r.client, "MyProjects", "project", state.ID.ValueString())
	switch {
	case err != nil:
		resp.Diagnostics.AddError("Cannot read project", err.Error())
	case p == nil:
		resp.State.RemoveResource(ctx)
	default:
		state.Name = types.StringValue(p.Name)
		state.IsDefault = types.BoolValue(p.IsDefault)
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
}

func (r *projectResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan projectModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	args := map[string]any{"p_project": plan.ID.ValueString(), "p_name": plan.Name.ValueString()}
	if err := r.client.RPC(ctx, "MyProjectRename", args, nil); err != nil {
		resp.Diagnostics.AddError("Cannot rename project", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *projectResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state projectModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	args := map[string]any{"p_project": state.ID.ValueString()}
	if err := r.client.RPC(ctx, "MyProjectDelete", args, nil); err != nil {
		resp.Diagnostics.AddError("Cannot delete project", err.Error())
	}
}

func (r *projectResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
