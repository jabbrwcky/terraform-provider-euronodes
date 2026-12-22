package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestRecipe(t *testing.T) {
	f := newFake(t)
	f.recipes()
	const addr = "euronodes_cloudinit_recipe.t"
	config := func(name, data string) string {
		return f.providerConfig() + fmt.Sprintf("resource \"euronodes_cloudinit_recipe\" \"t\" {\n  name = %q\n  user_data = %q\n}\n", name, data)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             f.destroyed("VmCiRecipeList"),
		Steps: []resource.TestStep{
			{Config: config("nginx", "#cloud-config\n"), Check: resource.TestCheckResourceAttr(addr, "id", "101")},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true},
			{Config: config("web", "#cloud-config\npackages: [nginx]\n"), ConfigPlanChecks: updates(addr),
				Check: resource.TestCheckResourceAttr(addr, "id", "101")},
		},
	})
}
