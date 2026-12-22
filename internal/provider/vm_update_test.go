package provider

import (
	"context"
	"regexp"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/jabbrwcky/terraform-provider-euronodes/internal/client"
)

const ubuntu = "  template = \"Ubuntu 24.04\"\n"

func updateFake(t *testing.T, newID bool) *fakeAPI {
	f := vmFake(t)
	f.vmUpdates(newID)
	return f
}

func TestVMRebuild(t *testing.T) {
	f := updateFake(t, false)
	vmTest(t, f,
		resource.TestStep{Config: vmConfig(f, debian)},
		resource.TestStep{Config: vmConfig(f, ubuntu), ConfigPlanChecks: action(plancheck.ResourceActionUpdate),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(vmAddr, "id", "101"),
				resource.TestCheckResourceAttr(vmAddr, "root_password", "pw-102"),
			)},
	)
	f.assertCount(t, "VmRebuild", 1)
}

func TestVMRebuildProtected(t *testing.T) {
	f := updateFake(t, false)
	on := "  protected = true\n"
	vmTest(t, f,
		resource.TestStep{Config: vmConfig(f, debian+on)},
		resource.TestStep{Config: vmConfig(f, ubuntu+on), ExpectError: regexp.MustCompile(`protected`)},
		resource.TestStep{Config: vmConfig(f, debian+"  protected = false\n")},
	)
}

func TestVMUnprotectAndRebuild(t *testing.T) {
	f := updateFake(t, false)
	vmTest(t, f,
		resource.TestStep{Config: vmConfig(f, debian+"  protected = true\n")},
		resource.TestStep{Config: vmConfig(f, ubuntu+"  protected = false\n")},
	)
	if p, r := f.order("VmProtectionsSet"), f.order("VmRebuild"); p < 0 || p > r {
		t.Errorf("unprotect must come before the reinstall: %v", f.calls)
	}
}

func TestVMRebuildAndProtect(t *testing.T) {
	f := updateFake(t, false)
	vmTest(t, f,
		resource.TestStep{Config: vmConfig(f, debian)},
		resource.TestStep{Config: vmConfig(f, ubuntu+"  protected = true\n")},
		resource.TestStep{Config: vmConfig(f, ubuntu+"  protected = false\n")},
	)
	if r, p := f.order("VmRebuild"), f.calls; r < 0 || indexOf(p, "VmProtectionsSet") < r {
		t.Errorf("protect must come after the reinstall: %v", p)
	}
}

func indexOf(s []string, v string) int {
	for i, x := range s {
		if x == v {
			return i
		}
	}
	return -1
}

func TestVMMove(t *testing.T) {
	f := updateFake(t, false)
	vmTest(t, f,
		resource.TestStep{Config: vmConfig(f, debian+"  project_id = \"p-1\"\n  vlan_tag = 1\n")},
		resource.TestStep{Config: vmConfig(f, debian+"  project_id = \"p-2\"\n  vlan_tag = 2\n"),
			ConfigPlanChecks: action(plancheck.ResourceActionUpdate),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(vmAddr, "project_id", "p-2"),
				resource.TestCheckResourceAttr(vmAddr, "vlan_tag", "2"),
			)},
		resource.TestStep{Config: vmConfig(f, debian+"  project_id = \"p-2\"\n"),
			Check: resource.TestCheckNoResourceAttr(vmAddr, "vlan_tag")},
	)
	f.assertCount(t, "VmVlanNicDel", 2)
	f.assertCount(t, "VmVlanVmsAdd", 2)
	f.assertCount(t, "MyProjectSet", 1)
}

func TestVMReplace(t *testing.T) {
	f := updateFake(t, false)
	step := func(name, plan, location string) resource.TestStep {
		return resource.TestStep{
			Config: f.providerConfig() + "resource \"euronodes_vm\" \"t\" {\n name = \"" + name + "\"\n plan = \"" + plan +
				"\"\n location = \"" + location + "\"\n" + debian + "}\n",
			ConfigPlanChecks: action(plancheck.ResourceActionDestroyBeforeCreate),
		}
	}
	first := step("web-1", "K2R4", "CZ")
	first.ConfigPlanChecks = resource.ConfigPlanChecks{}
	vmTest(t, f, first, step("web-2", "K2R4", "CZ"), step("web-2", "K4R8", "CZ"), step("web-2", "K4R8", "DE"))
}

func TestVMImportThenTemplate(t *testing.T) {
	f := updateFake(t, false)
	f.tables["MyVMs"] = []row{{"vmid": 500, "provisioned_id": "u-500", "name": "web-1", "model": "K2R4", "region": "CZ",
		"project": "p-1", "is_locked": false, "vlan": nil}}
	config := vmConfig(f, ubuntu)
	vmTest(t, f,
		resource.TestStep{Config: config, ResourceName: vmAddr, ImportState: true, ImportStateId: "500", ImportStatePersist: true},
		resource.TestStep{Config: config, ConfigPlanChecks: action(plancheck.ResourceActionUpdate)},
	)
	f.assertCount(t, "VmRebuild", 0)
}

func TestVMRebuildNewID(t *testing.T) {
	f := updateFake(t, true)
	vmTest(t, f,
		resource.TestStep{Config: vmConfig(f, debian)},
		resource.TestStep{Config: vmConfig(f, ubuntu), Check: resource.TestCheckResourceAttr(vmAddr, "provisioned_id", "u-102")},
		resource.TestStep{PreConfig: func() { f.set("provisioned_id", "u-late") }, Config: vmConfig(f, ubuntu), PlanOnly: true},
	)
	f.assertCount(t, "VmCreate", 1)
}

func TestVMRebuildReplaces(t *testing.T) {
	for name, tc := range map[string]struct{ before, after string }{
		"userData": {debian + "  user_data = \"x\"\n", ubuntu + "  user_data = \"x\"\n"},
		"recipe":   {debian + "  cloudinit_recipe_id = 7\n", ubuntu + "  cloudinit_recipe_id = 7\n"},
		"stack":    {debian, "  template = \"Docker (Debian)\"\n"},
	} {
		t.Run(name, func(t *testing.T) {
			f := updateFake(t, false)
			vmTest(t, f,
				resource.TestStep{Config: vmConfig(f, tc.before)},
				resource.TestStep{Config: vmConfig(f, tc.after), ConfigPlanChecks: action(plancheck.ResourceActionDestroyBeforeCreate)},
			)
			f.assertCount(t, "VmRebuild", 0)
		})
	}
}

func TestVMRebuildPasswordLoginWarning(t *testing.T) {
	ctx := context.Background()
	f := updateFake(t, false)
	r := &vmResource{withClient{client.New(f.server.URL, "k", "test")}}
	var s fwresource.SchemaResponse
	r.Schema(ctx, fwresource.SchemaRequest{}, &s)

	m := vmModel{Template: types.StringValue("Debian 13"), PermitRootPassword: types.BoolValue(false)}
	state := tfsdk.State{Schema: s.Schema}
	if d := state.Set(ctx, m); d.HasError() {
		t.Fatal(d)
	}
	m.Template = types.StringValue("Ubuntu 24.04")
	plan := tfsdk.Plan{Schema: s.Schema}
	if d := plan.Set(ctx, m); d.HasError() {
		t.Fatal(d)
	}
	resp := &fwresource.ModifyPlanResponse{Plan: plan}
	r.ModifyPlan(ctx, fwresource.ModifyPlanRequest{State: state, Plan: plan}, resp)
	if resp.Diagnostics.HasError() || resp.Diagnostics.WarningsCount() != 1 || len(resp.RequiresReplace) != 0 {
		t.Fatalf("diagnostics %v, replace %v", resp.Diagnostics, resp.RequiresReplace)
	}
}

func TestVMProtectWaitsForReinstall(t *testing.T) {
	f := updateFake(t, false)
	rebuild, protect := f.rpc["VmRebuild"], f.rpc["VmProtectionsSet"]
	unread := -1
	f.rpc["VmRebuild"] = func(a row) (any, error) {
		// The VM still reports running for a while before it goes down.
		f.power = []string{"running", "running", "stopped", "stopped", "running"}
		return rebuild(a)
	}
	f.rpc["VmProtectionsSet"] = func(a row) (any, error) {
		if unread < 0 {
			unread = len(f.power)
		}
		return protect(a)
	}
	vmTest(t, f,
		resource.TestStep{Config: vmConfig(f, debian)},
		resource.TestStep{Config: vmConfig(f, ubuntu+"  protected = true\n")},
		resource.TestStep{Config: vmConfig(f, ubuntu+"  protected = false\n")},
	)
	if unread != 0 {
		t.Errorf("protected while %d states of the reinstall were still to come", unread)
	}
}
