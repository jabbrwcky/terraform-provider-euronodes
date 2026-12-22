package provider

import (
	"errors"
	"fmt"
	"regexp"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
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

func shortVMTimeout(t *testing.T) {
	old := vmTimeout
	vmTimeout = 100 * time.Millisecond
	t.Cleanup(func() { vmTimeout = old })
}

// A VM that is slow to show must be kept, never deleted and ordered again.
func TestVMNeverAppears(t *testing.T) {
	f := vmFake(t)
	f.hideNewVMs = true
	shortVMTimeout(t)
	vmTest(t, f,
		resource.TestStep{Config: vmConfig(f, debian), Check: resource.TestCheckResourceAttr(vmAddr, "root_password", "pw-101")},
		resource.TestStep{Config: vmConfig(f, debian)},
		resource.TestStep{
			PreConfig: func() { f.mu.Lock(); defer f.mu.Unlock(); f.hideNewVMs, f.delay = false, 0 },
			Config:    vmConfig(f, debian),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(vmAddr, "id", "101"),
				func(*terraform.State) error {
					if c, d := f.count("VmCreate"), f.count("VmDelete"); c != 1 || d != 0 {
						return fmt.Errorf("%d orders, %d deletes", c, d)
					}
					return nil
				},
			),
		},
	)
}

func TestVMListingError(t *testing.T) {
	f := vmFake(t)
	f.failNewReads = 2
	vmTest(t, f, resource.TestStep{Config: vmConfig(f, debian), Check: resource.TestCheckResourceAttr(vmAddr, "id", "101")})
	f.assertCount(t, "VmCreate", 1)
}

func TestVMVLANRefused(t *testing.T) {
	f := vmFake(t)
	attach := f.rpc["VmVlanVmsAdd"]
	refused := false
	f.rpc["VmVlanVmsAdd"] = func(a row) (any, error) {
		if !refused {
			refused = true
			return nil, errors.New("VM is busy")
		}
		return attach(a)
	}
	config := vmConfig(f, debian+"  vlan_tag = 1007\n")
	vmTest(t, f,
		resource.TestStep{Config: config, ExpectNonEmptyPlan: true},
		resource.TestStep{Config: config, ConfigPlanChecks: action(plancheck.ResourceActionUpdate),
			Check: resource.TestCheckResourceAttr(vmAddr, "vlan_tag", "1007")},
	)
	f.assertCount(t, "VmCreate", 1)
	f.assertCount(t, "VmDelete", 1)
}

// An order of the same name is still in flight, for example after a gateway timeout.
func TestVMSameNameInFlight(t *testing.T) {
	f := vmFake(t)
	f.pending = []row{{"vmid": 90, "provisioned_id": "u-90", "name": "web-1"}}
	f.delay = 3
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    []resource.TestStep{{Config: vmConfig(f, debian), ExpectError: regexp.MustCompile(`already exists`)}},
	})
	if f.seq != 100 {
		t.Error("a second VM was ordered")
	}
}

func TestVMSameNameNotListed(t *testing.T) {
	f := vmFake(t)
	f.hideNewVMs = true
	shortVMTimeout(t)
	vmTest(t, f,
		resource.TestStep{
			// b waits for a, so that a always wins.
			Config:      f.providerConfig() + vmBlock("a", "web-1", debian) + vmBlock("b", "web-1", debian+"  depends_on = [euronodes_vm.a]\n"),
			ExpectError: regexp.MustCompile(`already ordered`),
		},
		resource.TestStep{
			PreConfig: func() {
				f.mu.Lock()
				defer f.mu.Unlock()
				f.hideNewVMs, f.delay = false, 0
			},
			Config: f.providerConfig() + vmBlock("a", "web-1", debian),
		},
	)
	f.assertCount(t, "VmCreate", 1)
}

// Input errors must show at plan time, before a replacement deletes the old VM.
func TestVMBadReplacement(t *testing.T) {
	f := vmFake(t)
	data := debian + "  user_data = \"x\"\n"
	replace := func(name, plan, template string) string {
		return f.providerConfig() + fmt.Sprintf("resource \"euronodes_vm\" \"t\" {\n name = %q\n plan = %q\n location = \"CZ\"\n template = %q\n user_data = \"x\"\n}\n", name, plan, template)
	}
	bad := func(config, want string) resource.TestStep {
		return resource.TestStep{Config: config, ExpectError: regexp.MustCompile(want)}
	}
	vmTest(t, f,
		resource.TestStep{Config: vmConfig(f, data)},
		bad(replace("web-1", "K9R9", "Debian 13"), `not offered`),
		bad(replace("web-1", "K2R4", "Debain 13"), `no template named`),
		resource.TestStep{
			PreConfig: func() {
				f.mu.Lock()
				defer f.mu.Unlock()
				f.tables["MyVMs"] = append(f.tables["MyVMs"], row{"vmid": 7, "name": "taken"})
			},
			Config: replace("taken", "K2R4", "Debian 13"), ExpectError: regexp.MustCompile(`already exists`),
		},
		resource.TestStep{
			PreConfig: func() {
				f.assertCount(t, "VmDelete", 0)
				f.mu.Lock()
				defer f.mu.Unlock()
				f.remove("MyVMs", "vmid", 7)
			},
			Config: vmConfig(f, data),
		},
	)
}

func TestVMSlowDelete(t *testing.T) {
	f := vmFake(t)
	f.deleteDelay = 600 * time.Millisecond
	vmTest(t, f, resource.TestStep{Config: vmConfig(f, debian)})
}

// The API can list a new VM before all its values are there.
func TestVMListedIncomplete(t *testing.T) {
	f := vmFake(t)
	f.bare = true
	config := vmConfig(f, debian+"  project_id = \"p-1\"\n")
	vmTest(t, f,
		resource.TestStep{Config: config, ExpectNonEmptyPlan: true},
		resource.TestStep{
			PreConfig: func() {
				f.assertCount(t, "VmDelete", 0)
				f.set("provisioned_id", "u-101")
				f.set("project", "p-1")
				f.set("model", "K2R4")
				f.set("region", "CZ")
			},
			Config: config, PlanOnly: true,
		},
	)
	f.assertCount(t, "VmCreate", 1)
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
