package provider

import (
	"fmt"
	"regexp"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

const vmAddr = "euronodes_vm.t"

func vmBlock(label, name, extra string) string {
	return fmt.Sprintf(`resource "euronodes_vm" %q {
  name     = %q
  plan     = "K2R4"
  location = "CZ"
%s}
`, label, name, extra)
}

const debian = "  template = \"Debian 13\"\n"

func vmConfig(f *fakeAPI, extra string) string {
	return f.providerConfig() + vmBlock("t", "web-1", extra)
}

func vmFake(t *testing.T) *fakeAPI {
	f := newFake(t)
	f.vms()
	return f
}

func vmTest(t *testing.T, f *fakeAPI, steps ...resource.TestStep) {
	t.Helper()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             f.destroyed("MyVMs"),
		Steps:                    steps,
	})
}

func action(a plancheck.ResourceActionType) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(vmAddr, a)}}
}

func (f *fakeAPI) assertCount(t *testing.T, rpc string, want int) {
	t.Helper()
	if got := f.count(rpc); got != want {
		t.Errorf("%s called %d times, want %d", rpc, got, want)
	}
}

func TestVMBasic(t *testing.T) {
	f := vmFake(t)
	vmTest(t, f, resource.TestStep{
		Config: vmConfig(f, debian),
		Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(vmAddr, "id", "101"),
			resource.TestCheckResourceAttr(vmAddr, "ipv4", "203.0.113.10"),
			resource.TestCheckResourceAttr(vmAddr, "root_password", "pw-101"),
			resource.TestCheckResourceAttr(vmAddr, "project_id", "p-default"),
		),
	})
	if f.createArgs["p_tpl"] != float64(103) || f.createArgs["p_project"] != nil || f.createArgs["p_permit_root_password"] != true {
		t.Errorf("VmCreate args: %v", f.createArgs)
	}
}

func TestVMDuplicateName(t *testing.T) {
	f := vmFake(t)
	vmTest(t, f, resource.TestStep{
		Config:      f.providerConfig() + vmBlock("a", "web-1", debian) + vmBlock("b", "web-1", debian),
		ExpectError: regexp.MustCompile(`already exists`),
	})
	f.assertCount(t, "VmCreate", 1)
}

func TestVMInProgress(t *testing.T) {
	f := vmFake(t)
	f.busy = 1
	vmTest(t, f, resource.TestStep{Config: vmConfig(f, debian)})
	f.assertCount(t, "VmCreate", 2)
}

func TestVMNeverAppears(t *testing.T) {
	f := vmFake(t)
	f.hideNewVMs = true
	old := vmTimeout
	vmTimeout = 100 * time.Millisecond
	t.Cleanup(func() { vmTimeout = old })
	vmTest(t, f,
		resource.TestStep{Config: vmConfig(f, debian), ExpectError: regexp.MustCompile(`untaint`)},
		resource.TestStep{RefreshState: true, ExpectNonEmptyPlan: true,
			Check: resource.TestCheckResourceAttr(vmAddr, "root_password", "pw-101")},
		resource.TestStep{Config: vmConfig(f, debian), ExpectError: regexp.MustCompile(`not listed`)},
		resource.TestStep{
			PreConfig: func() {
				f.assertCount(t, "VmCreate", 1)
				f.mu.Lock()
				defer f.mu.Unlock()
				f.hideNewVMs, f.delay = false, 0
				vmTimeout = old
			},
			Config: vmConfig(f, debian),
		},
	)
}

func TestVMDeletedOutside(t *testing.T) {
	f := vmFake(t)
	vmTest(t, f,
		resource.TestStep{Config: vmConfig(f, debian)},
		resource.TestStep{
			PreConfig:        func() { f.mu.Lock(); defer f.mu.Unlock(); f.tables["MyVMs"] = nil },
			Config:           vmConfig(f, debian),
			ConfigPlanChecks: action(plancheck.ResourceActionCreate),
		},
	)
}

func TestVMReusedIDOtherName(t *testing.T) {
	f := vmFake(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: vmConfig(f, debian)},
			{
				PreConfig:        func() { f.set("provisioned_id", "u-other"); f.set("name", "theirs") },
				Config:           vmConfig(f, debian),
				ConfigPlanChecks: action(plancheck.ResourceActionCreate),
			},
		},
	})
	if f.rows("MyVMs") != 1 || f.tables["MyVMs"][0]["name"] != "theirs" {
		t.Errorf("the other VM must survive: %v", f.tables["MyVMs"])
	}
}

func TestVMReusedIDSameName(t *testing.T) {
	f := vmFake(t)
	vmTest(t, f,
		resource.TestStep{Config: vmConfig(f, debian)},
		resource.TestStep{
			PreConfig:   func() { f.set("provisioned_id", "u-other") },
			Config:      vmConfig(f, debian),
			ExpectError: regexp.MustCompile(`state rm`),
		},
		resource.TestStep{PreConfig: func() { f.set("provisioned_id", "u-101") }, Config: vmConfig(f, debian)},
	)
	f.assertCount(t, "VmDelete", 1)
}

func TestVMProtected(t *testing.T) {
	f := vmFake(t)
	on := debian + "  protected = true\n"
	vmTest(t, f,
		resource.TestStep{Config: vmConfig(f, on), Check: resource.TestCheckResourceAttr(vmAddr, "protected", "true")},
		resource.TestStep{Config: vmConfig(f, on), Destroy: true, ExpectError: regexp.MustCompile(`protected`)},
		resource.TestStep{PreConfig: func() { f.set("is_locked", false) }, Config: vmConfig(f, debian)},
	)
}

func TestVMVLANAtCreate(t *testing.T) {
	f := vmFake(t)
	vmTest(t, f, resource.TestStep{
		Config: vmConfig(f, debian+"  vlan_tag = 1007\n"),
		Check:  resource.TestCheckResourceAttr(vmAddr, "vlan_tag", "1007"),
	})
	f.assertCount(t, "VmVlanVmsAdd", 1)
}

func TestVMImport(t *testing.T) {
	f := vmFake(t)
	f.tables["MyVMs"] = []row{{"vmid": 500, "provisioned_id": "u-500", "name": "web-1", "model": "K2R4", "region": "CZ",
		"project": "p-1", "ip": "203.0.113.5", "is_locked": false, "vlan": nil}}
	config := vmConfig(f, debian+"  user_data = \"#cloud-config\"\n")
	vmTest(t, f,
		resource.TestStep{Config: config, ResourceName: vmAddr, ImportState: true, ImportStateId: "500", ImportStatePersist: true},
		resource.TestStep{Config: config, ConfigPlanChecks: action(plancheck.ResourceActionUpdate),
			Check: resource.TestCheckResourceAttr(vmAddr, "template", "Debian 13")},
		resource.TestStep{ResourceName: vmAddr, ImportState: true, ImportStateVerify: true,
			ImportStateVerifyIgnore: []string{"template", "dedicated_ipv4", "attach_keys", "permit_root_password", "user_data", "root_password"}},
	)
	f.assertCount(t, "VmCreate", 0)
	f.assertCount(t, "VmRebuild", 0)
}

func TestVMInvalidConfig(t *testing.T) {
	f := vmFake(t)
	bad := func(config, want string) resource.TestStep {
		return resource.TestStep{Config: config, ExpectError: regexp.MustCompile(want)}
	}
	vmTest(t, f,
		bad(f.providerConfig()+vmBlock("t", "web", debian), `at least 4`),
		bad(vmConfig(f, debian+"  user_data = \"x\"\n  cloudinit_recipe_id = 1\n"), `not both`),
		bad(vmConfig(f, "  template = \"Nope\"\n"), `no template named`),
	)
	f.assertCount(t, "VmCreate", 0)
}
