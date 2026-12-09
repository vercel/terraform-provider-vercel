package vercel_test

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

func testPerimetersTeam(t *testing.T) string {
	team := os.Getenv("VERCEL_TERRAFORM_TESTING_PERIMETERS_TEAM")
	if team == "" {
		t.Skip("VERCEL_TERRAFORM_TESTING_PERIMETERS_TEAM must be set to a team with Egress Firewall access")
	}
	return team
}

func perimeterCfg(team, config string) string {
	//lintignore:AT004
	return fmt.Sprintf(`
provider "vercel" {
  team = %q
}

%s
`, team, config)
}

func testCheckPerimeterDestroyed(c *client.Client, name string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return nil
		}
		_, err := c.GetPerimeter(context.TODO(), client.GetPerimeterRequest{TeamID: rs.Primary.Attributes["team_id"], IDOrName: rs.Primary.ID})
		if err == nil {
			return fmt.Errorf("perimeter %s still exists", rs.Primary.ID)
		}
		if !client.NotFound(err) {
			return fmt.Errorf("unexpected error checking perimeter %s: %w", rs.Primary.ID, err)
		}
		return nil
	}
}

func testAccPerimeterConfig(suffix, body string) string {
	return fmt.Sprintf(`
resource "vercel_project" "test" {
  name = "test-acc-perimeter-%[1]s"
}

resource "vercel_perimeter" "test" {
  name = "test-acc-perimeter-%[1]s"
%[2]s
}
`, suffix, body)
}

func TestAcc_PerimeterSecureCompute(t *testing.T) {
	team := testPerimetersTeam(t)
	network := os.Getenv("VERCEL_TERRAFORM_TESTING_PERIMETERS_NETWORK")
	networkID, region, ok := strings.Cut(network, "/")
	if !ok {
		t.Skip("VERCEL_TERRAFORM_TESTING_PERIMETERS_NETWORK must be set to network_id/region of a ready Secure Compute network")
	}
	name := "test-acc-perimeter-sc-" + acctest.RandStringFromCharSet(10, "abcdefghijklmnopqrstuvwxyz0123456789")
	networkBlock := fmt.Sprintf(`
    secure_compute_network {
      network_id = %q
      region     = %q
    }`, networkID, region)
	defaultSecureCompute := fmt.Sprintf(`
resource "vercel_perimeter" "test" {
  name = %q
  default_route {
    type = "secure_compute"%s
  }
  route {
    cidrs = ["203.0.113.0/24"]
    type  = "direct_internet"
  }
}
`, name, networkBlock)
	ruleSecureCompute := fmt.Sprintf(`
resource "vercel_perimeter" "test" {
  name = %q
  route {
    domains = ["*.partner.example"]
    type    = "secure_compute"%s
  }
}
`, name, networkBlock)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testCheckPerimeterDestroyed(testClient(t), "vercel_perimeter.test"),
		Steps: []resource.TestStep{
			{
				Config: perimeterCfg(team, defaultSecureCompute),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vercel_perimeter.test", "default_route.type", "secure_compute"),
					resource.TestCheckResourceAttr("vercel_perimeter.test", "default_route.secure_compute_network.0.network_id", networkID),
					resource.TestCheckTypeSetElemNestedAttrs("vercel_perimeter.test", "route.*", map[string]string{"type": "direct_internet", "cidrs.0": "203.0.113.0/24"}),
				),
			},
			{Config: perimeterCfg(team, defaultSecureCompute), PlanOnly: true},
			{
				Config: perimeterCfg(team, ruleSecureCompute),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr("vercel_perimeter.test", "default_route.type"),
					resource.TestCheckTypeSetElemNestedAttrs("vercel_perimeter.test", "route.*", map[string]string{"type": "secure_compute", "secure_compute_network.0.region": region}),
				),
			},
			{Config: perimeterCfg(team, ruleSecureCompute), PlanOnly: true},
		},
	})
}

func TestAcc_Perimeter(t *testing.T) {
	team := testPerimetersTeam(t)
	suffix := acctest.RandStringFromCharSet(10, "abcdefghijklmnopqrstuvwxyz0123456789")

	withWorkloads := testAccPerimeterConfig(suffix, `
  policy {
    allowed_domains = ["api.stripe.com", "*.stripe.com"]
    denied_cidrs    = ["198.51.100.0/24"]
  }

  authorized_workload {
    project_id     = vercel_project.test.id
    workload_types = ["function", "sandbox"]
  }

  route {
    domains = ["*.partner.example"]
    type    = "default"
  }
`)
	updated := testAccPerimeterConfig(suffix, `
  change_message = "Narrowed by acceptance test"

  policy {
    allowed_cidrs = ["203.0.113.0/24"]
  }

  authorized_workload {
    project_id     = vercel_project.test.id
    workload_types = ["function"]
  }
`)
	withoutWorkloads := testAccPerimeterConfig(suffix, `
  policy {
    block_all = true
  }
`)
	dataSources := `
data "vercel_perimeter" "by_id" {
  id = vercel_perimeter.test.id
}

data "vercel_perimeter" "by_name" {
  name = vercel_perimeter.test.name
}
`

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testCheckPerimeterDestroyed(testClient(t), "vercel_perimeter.test"),
		Steps: []resource.TestStep{
			{
				Config: perimeterCfg(team, withWorkloads),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr("vercel_perimeter.test", "id", regexp.MustCompile(`^pmtr_`)),
					resource.TestCheckResourceAttr("vercel_perimeter.test", "version", "1"),
					resource.TestCheckResourceAttr("vercel_perimeter.test", "policy.allowed_domains.#", "2"),
					resource.TestCheckResourceAttr("vercel_perimeter.test", "authorized_workload.#", "1"),
					resource.TestCheckTypeSetElemNestedAttrs("vercel_perimeter.test", "route.*", map[string]string{"type": "default", "domains.0": "*.partner.example"}),
				),
			},
			{Config: perimeterCfg(team, withWorkloads), PlanOnly: true},
			{
				Config: perimeterCfg(team, updated+dataSources),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vercel_perimeter.test", "version", "2"),
					resource.TestCheckResourceAttr("vercel_perimeter.test", "route.#", "0"),
					resource.TestCheckResourceAttrPair("data.vercel_perimeter.by_id", "name", "vercel_perimeter.test", "name"),
					resource.TestCheckResourceAttrPair("data.vercel_perimeter.by_name", "id", "vercel_perimeter.test", "id"),
					resource.TestCheckResourceAttr("data.vercel_perimeter.by_id", "policy.allowed_cidrs.0", "203.0.113.0/24"),
					resource.TestCheckResourceAttr("data.vercel_perimeter.by_id", "policy.block_all", "false"),
					resource.TestCheckResourceAttrPair("data.vercel_perimeter.by_id", "authorized_workload.0.project_id", "vercel_project.test", "id"),
					resource.TestCheckResourceAttr("data.vercel_perimeter.by_id", "default_route.type", "direct_internet"),
				),
			},
			{
				ResourceName:            "vercel_perimeter.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"change_message"},
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs, ok := s.RootModule().Resources["vercel_perimeter.test"]
					if !ok {
						return "", fmt.Errorf("vercel_perimeter.test not found in state")
					}
					return rs.Primary.Attributes["team_id"] + "/" + rs.Primary.Attributes["name"], nil
				},
			},
			{
				Config:      perimeterCfg(team, updated),
				Destroy:     true,
				ExpectError: regexp.MustCompile(`Perimeter still authorizes workloads`),
			},
			{
				Config: perimeterCfg(team, withoutWorkloads),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("vercel_perimeter.test", "policy.block_all", "true"),
					resource.TestCheckNoResourceAttr("vercel_perimeter.test", "authorized_workload.0.project_id"),
				),
			},
		},
	})
}
