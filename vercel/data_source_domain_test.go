package vercel_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAcc_DomainDataSource(t *testing.T) {
	domain := "tf-" + acctest.RandString(20) + ".test"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccDomainDestroy(testClient(t), testTeam(t), domain),
		Steps: []resource.TestStep{
			{
				Config: cfg(testAccDomainDataSourceConfig(domain)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.vercel_domain.test", "name", domain),
					// Compare the lookup with the domain Terraform just added.
					resource.TestCheckResourceAttrPair("data.vercel_domain.test", "id", "vercel_domain.test", "id"),
					resource.TestCheckResourceAttrPair("data.vercel_domain.test", "team_id", "vercel_domain.test", "team_id"),
					resource.TestCheckResourceAttrPair("data.vercel_domain.test", "zone", "vercel_domain.test", "zone"),
					resource.TestCheckResourceAttrPair("data.vercel_domain.test", "created_at", "vercel_domain.test", "created_at"),
					resource.TestCheckResourceAttrPair("data.vercel_domain.test", "nameservers.#", "vercel_domain.test", "nameservers.#"),
					resource.TestCheckResourceAttrSet("vercel_domain.test", "intended_nameservers.0"),
					resource.TestCheckResourceAttrPair("data.vercel_domain.test", "intended_nameservers.0", "vercel_domain.test", "intended_nameservers.0"),
				),
			},
		},
	})
}

func testAccDomainDataSourceConfig(domain string) string {
	return fmt.Sprintf(`
resource "vercel_domain" "test" {
  name = "%[1]s"
  zone = true
}

data "vercel_domain" "test" {
  name = vercel_domain.test.name
}
`, domain)
}
