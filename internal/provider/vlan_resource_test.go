package provider

import (
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func vlanConfig(f *fakeAPI, body string) string {
	return f.providerConfig() + "resource \"euronodes_vlan\" \"t\" {\n" + body + "\n}\n"
}

func TestVLAN(t *testing.T) {
	f := newFake(t)
	f.vlans()
	const addr = "euronodes_vlan.t"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             f.destroyed("VmVlans"),
		Steps: []resource.TestStep{
			{Config: vlanConfig(f, `note = "db"`), Check: resource.TestCheckResourceAttr(addr, "id", "101")},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true},
			{Config: vlanConfig(f, `note = "cache"`), ConfigPlanChecks: updates(addr),
				Check: resource.TestCheckResourceAttr(addr, "id", "101")},
			{Config: vlanConfig(f, ""), Check: resource.TestCheckNoResourceAttr(addr, "note")},
			{Config: vlanConfig(f, ""), PlanOnly: true},
		},
	})
}

func TestVLANLongNote(t *testing.T) {
	f := newFake(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      vlanConfig(f, `note = "`+strings.Repeat("x", 65)+`"`),
			ExpectError: regexp.MustCompile(`64`),
		}},
	})
}
