package provider

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.ResourceWithImportState = &sshKeyResource{}

	keyTypes = []string{"ssh-ed25519", "ssh-rsa", "ecdsa-sha2-nistp256", "ssh-dss"}
)

// keyBody returns type and base64 data of a public key, without the comment.
func keyBody(s string) (string, error) {
	s = strings.TrimSpace(s)
	fields := strings.Fields(s)
	if strings.ContainsAny(s, "\r\n") || len(fields) < 2 || !slices.Contains(keyTypes, fields[0]) {
		return "", errors.New("not a single public key of type " + strings.Join(keyTypes, ", "))
	}
	return fields[0] + " " + fields[1], nil
}

func sameKey(a, b string) bool {
	x, errA := keyBody(a)
	y, errB := keyBody(b)
	return errA == nil && errB == nil && x == y
}

// keepSameKey hides a change of comment or whitespace only.
type keepSameKey struct{}

func (keepSameKey) Description(context.Context) string           { return "Ignores a new key comment." }
func (m keepSameKey) MarkdownDescription(context.Context) string { return "Ignores a new key comment." }
func (keepSameKey) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !req.StateValue.IsNull() && !req.PlanValue.IsUnknown() && sameKey(req.StateValue.ValueString(), req.PlanValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
}

// replaceUnlessImported skips replacement while the prior value is unknown to the API, as after an import.
func replaceUnlessImported() planmodifier.String {
	return stringplanmodifier.RequiresReplaceIf(
		func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = !req.StateValue.IsNull()
		}, "Replaces the key.", "Replaces the key.")
}

type sshKeyResource struct{ withClient }

type sshKeyModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	PublicKey types.String `tfsdk:"public_key"`
	Name      types.String `tfsdk:"name"`
}

type apiKey struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Key  string `json:"ssh_key"`
}

func newSSHKeyResource() resource.Resource { return &sshKeyResource{} }

func (r *sshKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ssh_key"
}

func (r *sshKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An SSH public key saved in a project. VMs that already have the key keep it after a delete.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Key id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"project_id": schema.StringAttribute{Required: true,
				MarkdownDescription: "Project that holds the key. The API does not report it, so Terraform cannot detect a moved key.",
				PlanModifiers:       []planmodifier.String{replaceUnlessImported()}},
			"public_key": schema.StringAttribute{Required: true, MarkdownDescription: "One public key.",
				PlanModifiers: []planmodifier.String{keepSameKey{}, replaceUnlessImported()}},
			"name": schema.StringAttribute{Optional: true, Computed: true,
				MarkdownDescription: "Key name. Defaults to the key comment.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		},
	}
}

// match returns the listed key with the same type and data, or nil.
func (r *sshKeyResource) match(ctx context.Context, key string) (*apiKey, error) {
	var keys []apiKey
	if err := r.client.Get(ctx, "MySSHKeys", nil, &keys); err != nil {
		return nil, err
	}
	for _, k := range keys {
		if sameKey(k.Key, key) {
			return &k, nil
		}
	}
	return nil, nil
}

func (r *sshKeyResource) rename(ctx context.Context, id, name string) error {
	return r.client.RPC(ctx, "UpdateSSHKeyName", map[string]any{"p_ssh_key_id": id, "p_name": name}, nil)
}

func (r *sshKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan sshKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	key := strings.TrimSpace(plan.PublicKey.ValueString())
	if _, err := keyBody(key); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("public_key"), "Invalid public key", err.Error())
		return
	}
	found, err := r.match(ctx, key)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read SSH keys", err.Error())
		return
	}
	if found != nil {
		resp.Diagnostics.AddError("SSH key already exists",
			fmt.Sprintf("This key already exists. To manage it, import it with id %s.", found.ID))
		return
	}
	args := map[string]any{"p_project": plan.ProjectID.ValueString(), "p_ssh_keys": key}
	if err := r.client.RPC(ctx, "UploadSSHKeys", args, nil); err != nil {
		resp.Diagnostics.AddError("Cannot upload SSH key", err.Error())
		return
	}
	err = waitFor(ctx, r.client, func(ctx context.Context) (bool, error) {
		found, err = r.match(ctx, key)
		return found != nil, err
	})
	if err != nil {
		resp.Diagnostics.AddError("The API did not accept the SSH key",
			"The upload returned no error, but the key is not listed: "+err.Error())
		return
	}
	want := plan.Name
	plan.ID = types.StringValue(found.ID)
	plan.Name = types.StringValue(found.Name)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	if !want.IsUnknown() && !want.IsNull() && want.ValueString() != found.Name {
		if err := r.rename(ctx, found.ID, want.ValueString()); err != nil {
			resp.Diagnostics.AddError("Cannot name SSH key", err.Error())
			return
		}
		plan.Name = want
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	}
}

func (r *sshKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state sshKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	k, err := getOne[apiKey](ctx, r.client, "MySSHKeys", "id", state.ID.ValueString())
	switch {
	case err != nil:
		resp.Diagnostics.AddError("Cannot read SSH key", err.Error())
	case k == nil:
		resp.State.RemoveResource(ctx)
	default:
		state.Name = types.StringValue(k.Name)
		if !sameKey(state.PublicKey.ValueString(), k.Key) {
			state.PublicKey = types.StringValue(k.Key)
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
}

// Update renames the key, or records the project id after an import.
func (r *sshKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state sshKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Name.Equal(state.Name) {
		if err := r.rename(ctx, plan.ID.ValueString(), plan.Name.ValueString()); err != nil {
			resp.Diagnostics.AddError("Cannot rename SSH key", err.Error())
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *sshKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state sshKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	args := map[string]any{"p_ssh_key_ids": []string{state.ID.ValueString()}}
	if err := r.client.RPC(ctx, "DeleteSSHKeys", args, nil); err != nil {
		resp.Diagnostics.AddError("Cannot delete SSH key", err.Error())
	}
}

func (r *sshKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
