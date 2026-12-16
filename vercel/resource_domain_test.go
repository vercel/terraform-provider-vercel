package vercel_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

func TestAcc_Domain(t *testing.T) {
	domain := "tf-" + acctest.RandString(20) + ".test"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccDomainDestroy(testClient(t), testTeam(t), domain),
		Steps: []resource.TestStep{
			// Create and Read testing, with the optional zone field explicitly set.
			{
				Config: cfg(testAccDomainConfig(domain, false)),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccDomainExists(testClient(t), testTeam(t), domain),
					resource.TestCheckResourceAttr("vercel_domain.test", "name", domain),
					resource.TestCheckResourceAttrSet("vercel_domain.test", "id"),
					resource.TestCheckResourceAttrSet("vercel_domain.test", "team_id"),
					resource.TestCheckResourceAttr("vercel_domain.test", "zone", "false"),
					resource.TestCheckResourceAttrSet("vercel_domain.test", "created_at"),
				),
			},
			// Updating zone is applied in place via PATCH and must not replace the domain.
			{
				Config: cfg(testAccDomainConfig(domain, true)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("vercel_domain.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vercel_domain.test", "zone", "true"),
					resource.TestCheckResourceAttrSet("vercel_domain.test", "intended_nameservers.0"),
				),
			},
			// Omitting zone after enabling it must not disable an existing zone.
			{
				Config: cfg(testAccDomainConfigMinimal(domain)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			// Import testing via team_id/domain.
			{
				ResourceName:      "vercel_domain.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return testTeam(t) + "/" + domain, nil
				},
			},
		},
	})
}

func TestAcc_DomainMinimal(t *testing.T) {
	domain := "tf-" + acctest.RandString(20) + ".test"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccDomainDestroy(testClient(t), testTeam(t), domain),
		Steps: []resource.TestStep{
			// Creating with only the required name should populate the computed defaults.
			{
				Config: cfg(testAccDomainConfigMinimal(domain)),
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccDomainExists(testClient(t), testTeam(t), domain),
					resource.TestCheckResourceAttr("vercel_domain.test", "name", domain),
					resource.TestCheckResourceAttrSet("vercel_domain.test", "id"),
					resource.TestCheckResourceAttr("vercel_domain.test", "zone", "false"),
					resource.TestCheckResourceAttrSet("vercel_domain.test", "created_at"),
				),
			},
			// Import testing via the bare domain name (provider team default applies).
			{
				ResourceName:      "vercel_domain.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateId:     domain,
			},
		},
	})
}

func testAccDomainExists(testClient *client.Client, teamID, domain string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		_, err := testClient.GetDomain(context.TODO(), domain, teamID)
		return err
	}
}

func testAccDomainDestroy(testClient *client.Client, teamID, domain string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		_, err := testClient.GetDomain(context.TODO(), domain, teamID)
		if err == nil {
			return fmt.Errorf("expected not_found error, but got no error")
		}
		if !client.DomainNotFound(err, domain) {
			return fmt.Errorf("Unexpected error checking for deleted domain: %s", err)
		}
		return nil
	}
}

func testAccDomainConfig(domain string, zone bool) string {
	return fmt.Sprintf(`
resource "vercel_domain" "test" {
  name = "%[1]s"
  zone = %[2]t
}
`, domain, zone)
}

func testAccDomainConfigMinimal(domain string) string {
	return fmt.Sprintf(`
resource "vercel_domain" "test" {
  name = "%[1]s"
}
`, domain)
}
