package provider

import (
	"context"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.ResourceWithImportState = &recipeResource{}

// importInt64 imports a resource whose id is a number.
func importInt64(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", "The id must be a number: "+err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

func idAttribute(desc string) schema.Int64Attribute {
	return schema.Int64Attribute{Computed: true, MarkdownDescription: desc,
		PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}}
}

type recipeResource struct{ withClient }

type recipeModel struct {
	ID       types.Int64  `tfsdk:"id"`
	Name     types.String `tfsdk:"name"`
	UserData types.String `tfsdk:"user_data"`
}

type apiRecipe struct {
	Name     string `json:"name"`
	UserData string `json:"userdata"`
}

func newRecipeResource() resource.Resource { return &recipeResource{} }

func (r *recipeResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_cloudinit_recipe"
}

func (r *recipeResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Saved cloud-init user-data that runs on the first boot of a new VM.",
		Attributes: map[string]schema.Attribute{
			"id":   idAttribute("Recipe id."),
			"name": schema.StringAttribute{Required: true, MarkdownDescription: "Recipe name."},
			"user_data": schema.StringAttribute{Required: true,
				MarkdownDescription: "Cloud-init user-data, starting with `#cloud-config`. The API does not check it."},
		},
	}
}

func (r *recipeResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan recipeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var id int64
	args := map[string]any{"p_name": plan.Name.ValueString(), "p_userdata": plan.UserData.ValueString()}
	if err := r.client.RPC(ctx, "VmCiRecipeCreate", args, &id); err != nil {
		resp.Diagnostics.AddError("Cannot create recipe", err.Error())
		return
	}
	plan.ID = types.Int64Value(id)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *recipeResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state recipeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := getOne[apiRecipe](ctx, r.client, "VmCiRecipeList", "id", state.ID.ValueInt64())
	switch {
	case err != nil:
		resp.Diagnostics.AddError("Cannot read recipe", err.Error())
	case got == nil:
		resp.State.RemoveResource(ctx)
	default:
		state.Name = types.StringValue(got.Name)
		state.UserData = types.StringValue(got.UserData)
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
}

func (r *recipeResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan recipeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	args := map[string]any{"p_id": plan.ID.ValueInt64(), "p_name": plan.Name.ValueString(), "p_userdata": plan.UserData.ValueString()}
	if err := r.client.RPC(ctx, "VmCiRecipeUpdate", args, nil); err != nil {
		resp.Diagnostics.AddError("Cannot update recipe", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *recipeResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state recipeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	args := map[string]any{"p_ids": []int64{state.ID.ValueInt64()}}
	if err := r.client.RPC(ctx, "VmCiRecipesDelete", args, nil); err != nil {
		resp.Diagnostics.AddError("Cannot delete recipe", err.Error())
	}
}

func (r *recipeResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importInt64(ctx, req, resp)
}
