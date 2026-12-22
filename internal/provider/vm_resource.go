package provider

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jabbrwcky/terraform-provider-euronodes/internal/client"
)

// vmTimeout bounds the order of one VM. It is a variable so that tests can shorten it.
var vmTimeout = 15 * time.Minute

var (
	_ resource.ResourceWithImportState    = &vmResource{}
	_ resource.ResourceWithValidateConfig = &vmResource{}
	_ resource.ResourceWithModifyPlan     = &vmResource{}
)

// rebuiltKey marks a reinstall whose new provisioned_id is not yet seen.
const rebuiltKey = "rebuilt"

type vmResource struct{ withClient }

type vmModel struct {
	ID                 types.Int64  `tfsdk:"id"`
	ProvisionedID      types.String `tfsdk:"provisioned_id"`
	Name               types.String `tfsdk:"name"`
	Plan               types.String `tfsdk:"plan"`
	Location           types.String `tfsdk:"location"`
	Template           types.String `tfsdk:"template"`
	ProjectID          types.String `tfsdk:"project_id"`
	DedicatedIPv4      types.Bool   `tfsdk:"dedicated_ipv4"`
	AttachKeys         types.Bool   `tfsdk:"attach_keys"`
	PermitRootPassword types.Bool   `tfsdk:"permit_root_password"`
	CloudinitRecipeID  types.Int64  `tfsdk:"cloudinit_recipe_id"`
	UserData           types.String `tfsdk:"user_data"`
	VLANTag            types.Int64  `tfsdk:"vlan_tag"`
	Protected          types.Bool   `tfsdk:"protected"`
	IPv4               types.String `tfsdk:"ipv4"`
	IPv6               types.String `tfsdk:"ipv6"`
	MAC                types.String `tfsdk:"mac"`
	RootPassword       types.String `tfsdk:"root_password"`
}

func stringOrNull(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}

// fill copies what the API reports into the model.
func (m *vmModel) fill(v vm) {
	m.ID = types.Int64Value(v.VMID)
	m.ProvisionedID = stringOrNull(v.ProvisionedID)
	m.Name = types.StringValue(v.Name)
	m.Plan = types.StringValue(v.Model)
	m.Location = types.StringValue(v.Region)
	m.ProjectID = stringOrNull(v.Project)
	m.IPv4 = stringOrNull(v.IP)
	m.IPv6 = stringOrNull(v.IP6)
	m.MAC = stringOrNull(v.MAC)
	m.Protected = types.BoolValue(v.IsLocked)
	m.VLANTag = types.Int64Null()
	if v.VLAN != nil {
		m.VLANTag = types.Int64Value(v.VLAN.Tag)
	}
}

func newVMResource() resource.Resource { return &vmResource{} }

func (r *vmResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vm"
}

// unlessImported reports whether a change of a value that the API cannot read back replaces the VM.
// An imported VM has no template in state yet.
func unlessImported(ctx context.Context, state tfsdk.State, diags *diag.Diagnostics) bool {
	var template types.String
	diags.Append(state.GetAttribute(ctx, path.Root("template"), &template)...)
	return !template.IsNull()
}

const replaceText = "Replaces the VM."

func createOnlyBool(desc string, def bool) schema.BoolAttribute {
	return schema.BoolAttribute{
		Optional: true, Computed: true, Default: booldefault.StaticBool(def), MarkdownDescription: desc,
		PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplaceIf(
			func(ctx context.Context, req planmodifier.BoolRequest, resp *boolplanmodifier.RequiresReplaceIfFuncResponse) {
				resp.RequiresReplace = unlessImported(ctx, req.State, &resp.Diagnostics)
			}, replaceText, replaceText)},
	}
}

func replacedString(desc string) schema.StringAttribute {
	return schema.StringAttribute{Required: true, MarkdownDescription: desc,
		PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}}
}

func keptString(desc string) schema.StringAttribute {
	return schema.StringAttribute{Computed: true, MarkdownDescription: desc,
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}}
}

func (r *vmResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	password := keptString("Root password from the creation or the last reinstall. Stored in the Terraform state.")
	password.Sensitive = true
	resp.Schema = schema.Schema{
		MarkdownDescription: "A virtual machine. Replacing it deletes its disk and snapshots. " +
			"A new `template` reinstalls or replaces it, and the disk data is lost too. " +
			"A reinstall also removes snapshots and extra disk space. " +
			"The state holds the root password. Removing `vlan_tag` detaches the VM from its VLAN.",
		Attributes: map[string]schema.Attribute{
			"id":             idAttribute("VM id (`vmid`)."),
			"provisioned_id": keptString("Unique id of this VM instance."),
			"name":           replacedString("VM name, at least 4 characters. A change replaces the VM."),
			"plan":           replacedString("Plan code, such as `K2R4`. A change replaces the VM."),
			"location":       replacedString("Location code, such as `PT`, `CZ` or `DE`. A change replaces the VM."),
			"template": schema.StringAttribute{Required: true,
				MarkdownDescription: "Template name, such as `Debian 13`. A change erases the disk."},
			"project_id": schema.StringAttribute{Optional: true, Computed: true,
				MarkdownDescription: "Project of the VM. Defaults to the default project.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"dedicated_ipv4":       createOnlyBool("Give the VM a public IPv4 address. A change replaces the VM.", true),
			"attach_keys":          createOnlyBool("Install the SSH keys of the project. Add `depends_on` for the keys. A change replaces the VM.", false),
			"permit_root_password": createOnlyBool("Allow root to log in over SSH with the password. A change replaces the VM.", true),
			"cloudinit_recipe_id": schema.Int64Attribute{Optional: true,
				MarkdownDescription: "Saved recipe to run on first boot. A change replaces the VM, also when a deleted recipe " +
					"gets a new id. To keep the VM, add this attribute to `ignore_changes`.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplaceIf(
					func(ctx context.Context, req planmodifier.Int64Request, resp *int64planmodifier.RequiresReplaceIfFuncResponse) {
						resp.RequiresReplace = unlessImported(ctx, req.State, &resp.Diagnostics)
					}, replaceText, replaceText)}},
			"user_data": schema.StringAttribute{Optional: true, Sensitive: true,
				MarkdownDescription: "Cloud-init user-data to run on first boot. A change replaces the VM.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIf(
					func(ctx context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
						resp.RequiresReplace = unlessImported(ctx, req.State, &resp.Diagnostics)
					}, replaceText, replaceText)}},
			"vlan_tag": schema.Int64Attribute{Optional: true, MarkdownDescription: "VLAN of the VM. Without it, the VM is on no VLAN."},
			"protected": schema.BoolAttribute{Optional: true, Computed: true,
				MarkdownDescription: "A protected VM cannot be deleted or reinstalled. When unset, Terraform leaves the protection as it is.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}},
			"ipv4":          keptString("Public IPv4 address."),
			"ipv6":          keptString("IPv6 address."),
			"mac":           keptString("MAC address of the public interface."),
			"root_password": password,
		},
	}
}

func (r *vmResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m vmModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !m.Name.IsUnknown() && !m.Name.IsNull() && utf8.RuneCountInString(m.Name.ValueString()) < 4 {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid name", "A VM name has at least 4 characters.")
	}
	if !m.UserData.IsNull() && !m.CloudinitRecipeID.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("user_data"), "Conflicting cloud-init input",
			"Set user_data or cloudinit_recipe_id, not both. The API ignores user_data when a recipe is set.")
	}
}

// nullUnknowns makes a plan storable as state.
func (m *vmModel) nullUnknowns() {
	if m.ID.IsUnknown() {
		m.ID = types.Int64Null()
	}
	if m.Protected.IsUnknown() {
		m.Protected = types.BoolNull()
	}
	for _, s := range []*types.String{&m.ProvisionedID, &m.ProjectID, &m.IPv4, &m.IPv6, &m.MAC, &m.RootPassword} {
		if s.IsUnknown() {
			*s = types.StringNull()
		}
	}
}

func (r *vmResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vmModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	v, ok := r.order(ctx, &plan, resp)
	if !ok {
		return
	}
	// The VM is bought now. An error would mark it as tainted, and the next apply would delete it
	// and buy another. So later failures are warnings, and the next plan completes the work.
	// Planned values stay as they are, even when the first listing differs. The next refresh shows that.
	planned := plan
	wantVLAN, wantProtected := plan.VLANTag, plan.Protected.ValueBool()
	plan.fill(v)
	plan.Name, plan.Plan, plan.Location, plan.VLANTag = planned.Name, planned.Plan, planned.Location, wantVLAN
	if !planned.ProjectID.IsUnknown() {
		plan.ProjectID = planned.ProjectID
	}
	if wantProtected {
		plan.Protected = types.BoolValue(true)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)

	if !wantVLAN.IsNull() {
		if err := attachVLAN(ctx, r.client, v.VMID, wantVLAN.ValueInt64()); err != nil {
			resp.Diagnostics.AddWarning("The VM is not on the VLAN yet", "Run terraform apply again. Cause: "+err.Error())
		}
	}
	if wantProtected {
		if err := setProtected(ctx, r.client, v.VMID, true); err != nil {
			resp.Diagnostics.AddWarning("The VM is not protected yet", "Run terraform apply again. Cause: "+err.Error())
		}
	}
}

// order buys the VM and waits until it is listed. It holds the lock for the whole time,
// because the account allows one order at a time.
func (r *vmResource) order(ctx context.Context, plan *vmModel, resp *resource.CreateResponse) (vm, bool) {
	r.client.CreateMu.Lock()
	defer r.client.CreateMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, vmTimeout)
	defer cancel()

	name := plan.Name.ValueString()
	if r.client.Unlisted[name] {
		resp.Diagnostics.AddError("VM already ordered", fmt.Sprintf(
			"A VM named %s was already ordered and is not listed yet. Each VM needs its own name.", name))
		return vm{}, false
	}
	nameFree := func(ctx context.Context) error {
		existing, err := findVM(ctx, r.client, name)
		if err == nil && len(existing) > 0 {
			err = fmt.Errorf("a VM named %s already exists. To manage it, import it with id %d", name, existing[0].VMID)
		}
		return err
	}
	tpl, err := findTemplate(ctx, r.client, plan.Template.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("template"), "Cannot use the template", err.Error())
		return vm{}, false
	}
	var project *string
	if !plan.ProjectID.IsUnknown() {
		project = plan.ProjectID.ValueStringPointer()
	}
	password, err := orderVM(ctx, r.client, map[string]any{
		"p_model":                plan.Plan.ValueString(),
		"p_tpl":                  tpl.ID,
		"p_location":             plan.Location.ValueString(),
		"p_name":                 name,
		"p_project":              project,
		"p_dedicated_ip":         plan.DedicatedIPv4.ValueBool(),
		"p_attach_keys":          plan.AttachKeys.ValueBool(),
		"p_permit_root_password": plan.PermitRootPassword.ValueBool(),
		"p_cloudinit_id":         plan.CloudinitRecipeID.ValueInt64Pointer(),
		"p_cloudinit":            plan.UserData.ValueStringPointer(),
	}, nameFree)
	if errors.Is(err, errMaybeOrdered) {
		r.client.Unlisted[name] = true
	}
	if err != nil {
		resp.Diagnostics.AddError("Cannot create VM", err.Error())
		return vm{}, false
	}

	// The password is shown once, so save it before anything else can fail.
	saved := *plan
	saved.RootPassword = types.StringValue(password)
	saved.nullUnknowns()
	resp.Diagnostics.Append(resp.State.Set(ctx, saved)...)
	plan.RootPassword = saved.RootPassword

	var found []vm
	err = waitWithin(ctx, r.client, vmTimeout, func(ctx context.Context) (bool, error) {
		found, err = findVM(ctx, r.client, name)
		return len(found) == 1, err
	})
	if err != nil {
		r.client.Unlisted[name] = true
		resp.Diagnostics.AddWarning("The VM was ordered but is not listed yet", fmt.Sprintf(
			"Euronodes bills the VM %s. Its root password is in the state. A later terraform plan finds the VM "+
				"when it shows in the panel. Until then, its id and addresses are empty. If Euronodes never builds "+
				"the VM, remove it with terraform state rm. Cause: %s", name, err))
		return vm{}, false
	}
	return found[0], true
}

// current returns the VM of the state. gone is true when it no longer exists.
// After a reinstall, the VM can have a new provisioned_id.
func (r *vmResource) current(ctx context.Context, state vmModel, rebuilt bool, diags *diag.Diagnostics) (v *vm, gone bool) {
	found, err := vmByID(ctx, r.client, state.ID.ValueInt64())
	switch {
	case err != nil:
		diags.AddError("Cannot read VM", err.Error())
	case found == nil:
		return nil, true
	case state.ProvisionedID.IsNull() || found.ProvisionedID == state.ProvisionedID.ValueString():
		return found, false
	case found.Name != state.Name.ValueString():
		// Euronodes gave the id to another VM.
		return nil, true
	case rebuilt:
		return found, false
	default:
		diags.AddError("VM was recreated outside Terraform", fmt.Sprintf(
			"VM %d has the same name but another provisioned_id. Terraform does not touch it. "+
				"Run terraform state rm for this resource, then import the VM.", found.VMID))
	}
	return nil, false
}

func (r *vmResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vmModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The order did not finish: look for the VM by name.
	if state.ID.IsNull() && !state.Name.IsNull() {
		found, err := findVM(ctx, r.client, state.Name.ValueString())
		switch {
		case err != nil:
			resp.Diagnostics.AddError("Cannot read VMs", err.Error())
		case len(found) != 1:
			resp.Diagnostics.AddWarning("VM is not listed", fmt.Sprintf(
				"%d VMs are named %s. The state keeps the order.", len(found), state.Name.ValueString()))
		default:
			state.fill(found[0])
			resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
		}
		return
	}
	flag, d := req.Private.GetKey(ctx, rebuiltKey)
	resp.Diagnostics.Append(d...)
	v, gone := r.current(ctx, state, flag != nil, &resp.Diagnostics)
	switch {
	case gone:
		resp.State.RemoveResource(ctx)
	case v != nil:
		if flag != nil && v.ProvisionedID != state.ProvisionedID.ValueString() {
			resp.Diagnostics.Append(resp.Private.SetKey(ctx, rebuiltKey, nil)...)
		}
		state.fill(*v)
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
}

// ModifyPlan decides whether a new template reinstalls or replaces the VM.
func (r *vmResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || r.client == nil {
		return
	}
	var plan, state vmModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	// Terraform plans a replacement a second time without prior state, so this also
	// finds bad input before the old VM is deleted.
	if req.State.Raw.IsNull() {
		if !resp.Diagnostics.HasError() {
			r.validateOrder(ctx, plan, &resp.Diagnostics)
		}
		return
	}
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Name.IsUnknown() && !plan.Name.Equal(state.Name) {
		taken, err := findVM(ctx, r.client, plan.Name.ValueString())
		if err != nil {
			resp.Diagnostics.AddError("Cannot read VMs", err.Error())
		} else if len(taken) > 0 {
			resp.Diagnostics.AddAttributeError(path.Root("name"), "VM already exists",
				fmt.Sprintf("A VM named %s already exists.", plan.Name.ValueString()))
		}
	}
	if state.Template.IsNull() || plan.Template.Equal(state.Template) {
		return
	}
	// VmRebuild takes no cloud-init input.
	replace := !plan.UserData.IsNull() || !plan.CloudinitRecipeID.IsNull()
	if !replace && !plan.Template.IsUnknown() {
		tpl, err := findTemplate(ctx, r.client, plan.Template.ValueString())
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("template"), "Cannot use the template", err.Error())
			return
		}
		replace = !canRebuild(tpl)
	}
	if replace {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("template"))
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("root_password"), types.StringUnknown())...)
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("provisioned_id"), types.StringUnknown())...)
	if !plan.PermitRootPassword.ValueBool() {
		resp.Diagnostics.AddAttributeWarning(path.Root("permit_root_password"), "Check SSH password login after the reinstall",
			"permit_root_password is false, but the API documentation does not say whether a reinstall keeps this setting.")
	}
}

// validateOrder checks the values that would make VmCreate fail.
func (r *vmResource) validateOrder(ctx context.Context, plan vmModel, diags *diag.Diagnostics) {
	if !plan.Plan.IsUnknown() && !plan.Location.IsUnknown() {
		var offers []apiPlan
		err := r.client.Get(ctx, "GetVMPrices", url.Values{
			"model":    {client.Eq(plan.Plan.ValueString())},
			"location": {client.Eq(plan.Location.ValueString())},
		}, &offers)
		if err != nil {
			diags.AddError("Cannot read VM plans", err.Error())
		} else if len(offers) == 0 {
			diags.AddAttributeError(path.Root("plan"), "Plan not offered", fmt.Sprintf(
				"Plan %s is not offered in location %s, see the euronodes_vm_plans data source.",
				plan.Plan.ValueString(), plan.Location.ValueString()))
		}
	}
	if !plan.Template.IsUnknown() {
		if _, err := findTemplate(ctx, r.client, plan.Template.ValueString()); err != nil {
			diags.AddAttributeError(path.Root("template"), "Cannot use the template", err.Error())
		}
	}
}

// canRebuild reports whether VmRebuild can install the template.
func canRebuild(t apiTemplate) bool { return t.OSType != "Apps" && t.OSType != "Stacks" }

func (r *vmResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state vmModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if state.ID.IsNull() {
		resp.Diagnostics.AddError("VM is not listed yet", "The order of this VM did not finish. Try again when it shows in the panel.")
		return
	}
	flag, d := req.Private.GetKey(ctx, rebuiltKey)
	resp.Diagnostics.Append(d...)
	current, gone := r.current(ctx, state, flag != nil, &resp.Diagnostics)
	if gone {
		resp.Diagnostics.AddError("VM no longer exists", "Run terraform plan again.")
	}
	if current == nil {
		return
	}

	// done holds the values to keep if a later step fails.
	done := state
	err := r.apply(ctx, plan, state, &done, resp)
	if err == nil {
		password := done.RootPassword
		done = plan
		done.RootPassword = password
	}
	latest, readErr := vmByID(ctx, r.client, state.ID.ValueInt64())
	if latest != nil {
		done.fill(*latest)
	}
	done.nullUnknowns()
	resp.Diagnostics.Append(resp.State.Set(ctx, done)...)
	if err != nil {
		resp.Diagnostics.AddError("Cannot update VM", err.Error())
	} else if latest == nil {
		resp.Diagnostics.AddError("Cannot read VM after the update", fmt.Sprint(readErr))
	}
}

// apply runs the changes in an order that respects the VM protection.
func (r *vmResource) apply(ctx context.Context, plan, state vmModel, done *vmModel, resp *resource.UpdateResponse) error {
	id := state.ID.ValueInt64()
	protect := plan.Protected.ValueBool()
	if !protect && state.Protected.ValueBool() {
		if err := setProtected(ctx, r.client, id, false); err != nil {
			return err
		}
	}
	if !plan.ProjectID.IsUnknown() && !plan.ProjectID.Equal(state.ProjectID) {
		project := plan.ProjectID.ValueString()
		err := changeVM(ctx, r.client, "MyProjectSet", map[string]any{"p_vmids": []int64{id}, "p_project": project}, id,
			func(v vm) bool { return v.Project == project })
		if err != nil {
			return err
		}
	}
	if !plan.VLANTag.Equal(state.VLANTag) {
		if !state.VLANTag.IsNull() {
			err := changeVM(ctx, r.client, "VmVlanNicDel", map[string]any{"p_vmid": id}, id,
				func(v vm) bool { return v.VLAN == nil })
			if err != nil {
				return err
			}
		}
		if !plan.VLANTag.IsNull() {
			if err := attachVLAN(ctx, r.client, id, plan.VLANTag.ValueInt64()); err != nil {
				return err
			}
		}
	}
	rebuild := !state.Template.IsNull() && !plan.Template.Equal(state.Template)
	if rebuild {
		if err := r.rebuild(ctx, plan, done, resp); err != nil {
			return err
		}
		if err := r.awaitRebuild(ctx, id, &resp.Diagnostics); err != nil {
			return err
		}
	}
	if protect && !state.Protected.ValueBool() {
		return setProtected(ctx, r.client, id, true)
	}
	return nil
}

// awaitRebuild waits until the VM went down and runs again. The API has no better signal.
func (r *vmResource) awaitRebuild(ctx context.Context, id int64, diags *diag.Diagnostics) error {
	status := func(running bool) func(context.Context) (bool, error) {
		return func(ctx context.Context) (bool, error) {
			v, err := vmByID(ctx, r.client, id)
			return v != nil && (v.PowerStatus == "running") == running, err
		}
	}
	if err := waitWithin(ctx, r.client, rebuildStartTimeout, status(false)); err != nil {
		diags.AddWarning("Cannot confirm the reinstall", "The VM never stopped, so the reinstall may still be running.")
		return nil //nolint:nilerr // not seeing the VM stop is only a warning
	}
	if err := waitWithin(ctx, r.client, vmTimeout, status(true)); err != nil {
		return fmt.Errorf("the VM does not run after the reinstall: %w", err)
	}
	return nil
}

func (r *vmResource) rebuild(ctx context.Context, plan vmModel, done *vmModel, resp *resource.UpdateResponse) error {
	tpl, err := findTemplate(ctx, r.client, plan.Template.ValueString())
	if err != nil {
		return err
	}
	if !canRebuild(tpl) {
		return fmt.Errorf("a reinstall cannot install %s templates, run terraform apply again with -replace", tpl.OSType)
	}
	var out struct {
		Password string `json:"root_password"`
	}
	args := map[string]any{"p_vmid": done.ID.ValueInt64(), "p_tpl": tpl.ID, "p_attach_keys": plan.AttachKeys.ValueBool()}
	if err := r.client.RPC(ctx, "VmRebuild", args, &out); err != nil {
		return err
	}
	done.Template = plan.Template
	done.RootPassword = types.StringValue(out.Password)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, rebuiltKey, []byte("true"))...)
	return nil
}

func (r *vmResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vmModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var id int64
	if state.ID.IsNull() {
		found, err := findVM(ctx, r.client, state.Name.ValueString())
		if err != nil || len(found) != 1 {
			resp.Diagnostics.AddError("Cannot delete the VM", fmt.Sprintf(
				"The VM %s was ordered but is not listed exactly once (%d matches, error: %v). "+
					"Try again when it shows in the panel. If Euronodes never builds it, use terraform state rm.",
				state.Name.ValueString(), len(found), err))
			return
		}
		id = found[0].VMID
	} else {
		flag, d := req.Private.GetKey(ctx, rebuiltKey)
		resp.Diagnostics.Append(d...)
		v, gone := r.current(ctx, state, flag != nil, &resp.Diagnostics)
		if gone || v == nil {
			return
		}
		id = v.VMID
	}
	if err := r.client.RPC(ctx, "VmDelete", map[string]any{"p_vmids": []int64{id}}, nil); err != nil {
		resp.Diagnostics.AddError("Cannot delete VM", err.Error())
		return
	}
	err := waitWithin(ctx, r.client, deleteTimeout, func(ctx context.Context) (bool, error) {
		v, err := vmByID(ctx, r.client, id)
		return v == nil, err
	})
	if err != nil {
		resp.Diagnostics.AddError("The VM is still listed after its deletion", err.Error())
	}
}

func (r *vmResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importInt64(ctx, req, resp)
}
