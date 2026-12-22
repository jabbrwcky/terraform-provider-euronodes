package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func projectConfig(f *fakeAPI, name string) string {
	return f.providerConfig() + fmt.Sprintf("resource \"euronodes_project\" \"t\" {\n  name = %q\n}\n", name)
}

func updates(address string) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
	}}
}

func TestProject(t *testing.T) {
	f := newFake(t)
	f.projects()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             f.destroyed("MyProjects"),
		Steps: []resource.TestStep{
			{Config: projectConfig(f, "WEB"), Check: resource.TestCheckResourceAttr("euronodes_project.t", "id", "p-101")},
			{ResourceName: "euronodes_project.t", ImportState: true, ImportStateVerify: true},
			{Config: projectConfig(f, "WEB-LIVE"), ConfigPlanChecks: updates("euronodes_project.t"),
				Check: resource.TestCheckResourceAttr("euronodes_project.t", "id", "p-101")},
		},
	})
}

func TestProjectExists(t *testing.T) {
	f := newFake(t)
	f.projects()
	f.tables["MyProjects"] = []row{{"project": "p-1", "name": "WEB"}}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    []resource.TestStep{{Config: projectConfig(f, "WEB"), ExpectError: regexp.MustCompile(`(?s)already exists.*import`)}},
	})
	if f.count("MyProjectCreate") != 0 {
		t.Fatal("created despite the existing name")
	}
}

func TestProjectNameRule(t *testing.T) {
	f := newFake(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    []resource.TestStep{{Config: projectConfig(f, "web"), ExpectError: regexp.MustCompile(`UPPERCASE`)}},
	})
}
