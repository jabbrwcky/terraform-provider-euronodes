package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func dataSourceTest(t *testing.T, table string, rows []row, block, address string, checks map[string]string) {
	t.Helper()
	f := newFake(t)
	f.tables[table] = rows
	var fns []resource.TestCheckFunc
	for k, v := range checks {
		fns = append(fns, resource.TestCheckResourceAttr(address, k, v))
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: f.providerConfig() + block,
			Check:  resource.ComposeAggregateTestCheckFunc(fns...),
		}},
	})
}

func TestDataSourceVMPlans(t *testing.T) {
	dataSourceTest(t, "GetVMPrices", []row{
		{"model": "K1R2", "name": "Small", "category": "K", "location": "PT", "price": 4.5, "billing_cycle": "monthly", "base_cores": 1, "base_ram": 2, "base_disk": 40, "ip_price": 1.5},
		{"model": "K2R4", "location": "DE", "price": 9},
	}, `data "euronodes_vm_plans" "t" { location = "PT" }`, "data.euronodes_vm_plans.t", map[string]string{
		"plans.#": "1", "plans.0.model": "K1R2", "plans.0.price": "4.5", "plans.0.base_ram": "2", "plans.0.ip_price": "1.5",
	})
}

func TestDataSourceOSTemplates(t *testing.T) {
	dataSourceTest(t, "NewOrderGetSystems", []row{
		{"vmid": 103, "tpl_name": "Debian 13", "os_type": "debian", "is_default": true},
		{"vmid": 101, "tpl_name": "Ubuntu 24.04", "os_type": "ubuntu", "is_default": true},
	}, `data "euronodes_os_templates" "t" { os_type = "debian" }`, "data.euronodes_os_templates.t", map[string]string{
		"templates.#": "1", "templates.0.id": "103", "templates.0.name": "Debian 13", "templates.0.is_default": "true",
	})
}

func TestDataSourceProjects(t *testing.T) {
	dataSourceTest(t, "MyProjects", []row{
		{"project": "p-1", "name": "PROD", "is_default": true},
		{"project": "p-2", "name": "DEV", "is_default": false},
	}, `data "euronodes_projects" "t" { name = "DEV" }`, "data.euronodes_projects.t", map[string]string{
		"projects.#": "1", "projects.0.id": "p-2", "projects.0.is_default": "false",
	})
}
