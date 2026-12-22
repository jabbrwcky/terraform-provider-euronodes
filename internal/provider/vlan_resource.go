package provider

import (
	"context"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.ResourceWithImportState    = &vlanResource{}
	_ resource.ResourceWithValidateConfig = &vlanResource{}
)

type vlanResource struct{ withClient }

type vlanModel struct {
	ID   types.Int64  `tfsdk:"id"`
	Note types.String `tfsdk:"note"`
}

type apiVLAN struct {
	Note string `json:"note"`
}

func newVLANResource() resource.Resource { return &vlanResource{} }

func (r *vlanResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vlan"
}

func (r *vlanResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A private network between your VMs. An account can have 5. Attach VMs with `vlan_tag` of `euronodes_vm`.",
		Attributes: map[string]schema.Attribute{
			"id":   idAttribute("VLAN tag, assigned by Euronodes."),
			"note": schema.StringAttribute{Optional: true, MarkdownDescription: "Purpose of the VLAN, 64 characters at most."},
		},
	}
}

func (r *vlanResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var note types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("note"), &note)...)
	if utf8.RuneCountInString(note.ValueString()) > 64 {
		resp.Diagnostics.AddAttributeError(path.Root("note"), "Note too long", "A note has 64 characters at most.")
	}
}

func (r *vlanResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vlanModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var tag int64
	if err := r.client.RPC(ctx, "VmVlanCreate", map[string]any{"p_note": plan.Note.ValueStringPointer()}, &tag); err != nil {
		resp.Diagnostics.AddError("Cannot create VLAN", err.Error())
		return
	}
	plan.ID = types.Int64Value(tag)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *vlanResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vlanModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := getOne[apiVLAN](ctx, r.client, "VmVlans", "tag", state.ID.ValueInt64())
	switch {
	case err != nil:
		resp.Diagnostics.AddError("Cannot read VLAN", err.Error())
	case got == nil:
		resp.State.RemoveResource(ctx)
	default:
		// The API has no difference between no note and an empty one.
		if got.Note != "" {
			state.Note = types.StringValue(got.Note)
		} else if state.Note.ValueString() != "" {
			state.Note = types.StringNull()
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
}

func (r *vlanResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan vlanModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	args := map[string]any{"p_tag": plan.ID.ValueInt64(), "p_note": plan.Note.ValueString()}
	if err := r.client.RPC(ctx, "VmVlanNoteSet", args, nil); err != nil {
		resp.Diagnostics.AddError("Cannot change the VLAN note", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *vlanResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vlanModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.RPC(ctx, "VmVlanDel", map[string]any{"p_tag": state.ID.ValueInt64()}, nil); err != nil {
		resp.Diagnostics.AddError("Cannot delete VLAN", err.Error())
	}
}

func (r *vlanResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importInt64(ctx, req, resp)
}
