package vercel_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/vercel/terraform-provider-vercel/v5/client"
)

func TestAcc_AccessGroupResource(t *testing.T) {
	name := acctest.RandString(16)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testCheckAccessGroupDoesNotExist(testClient(t), testTeam(t), "vercel_access_group.test"),
		),
		Steps: []resource.TestStep{
			{
				Config: cfg(testAccResourceAccessGroup(name)),
				Check: resource.ComposeAggregateTestCheckFunc(
					testCheckAccessGroupExists(testClient(t), testTeam(t), "vercel_access_group.test"),
					resource.TestCheckResourceAttrSet("vercel_access_group.test", "id"),
					resource.TestCheckResourceAttr("vercel_access_group.test", "name", fmt.Sprintf("test-acc-%s", name)),
				),
			},
			{
				ResourceName:      "vercel_access_group.test",
				ImportState:       true,
				ImportStateIdFunc: getAccessGroupImportID("vercel_access_group.test"),
			},
			{
				Config: cfg(testAccResourceAccessGroupUpdated(name)),
				Check: resource.ComposeAggregateTestCheckFunc(
					testCheckAccessGroupExists(testClient(t), testTeam(t), "vercel_access_group.test"),
					resource.TestCheckResourceAttrSet("vercel_access_group.test", "id"),
					resource.TestCheckResourceAttr("vercel_access_group.test", "name", fmt.Sprintf("test-acc-%s-updated", name)),
				),
			},
		},
	})
}

func getAccessGroupImportID(n string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return "", fmt.Errorf("not found: %s", n)
		}

		if rs.Primary.ID == "" {
			return "", fmt.Errorf("no ID is set")
		}

		return fmt.Sprintf(
			"%s/%s",
			rs.Primary.Attributes["team_id"],
			rs.Primary.Attributes["access_group_id"],
		), nil
	}
}

func testCheckAccessGroupExists(testClient *client.Client, teamID string, n string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("not found: %s", n)
		}

		if rs.Primary.ID == "" {
			return fmt.Errorf("no ID is set")
		}

		_, err := testClient.GetAccessGroup(context.TODO(), client.GetAccessGroupRequest{
			TeamID:        teamID,
			AccessGroupID: rs.Primary.ID,
		})
		return err
	}
}

func testCheckAccessGroupDoesNotExist(testClient *client.Client, teamID string, n string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[n]
		if !ok {
			return fmt.Errorf("not found: %s", n)
		}

		if rs.Primary.ID == "" {
			return fmt.Errorf("no ID is set")
		}

		// Access groups are deleted asynchronously. Wait for the API to confirm deletion.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()

		req := client.GetAccessGroupRequest{
			TeamID:        teamID,
			AccessGroupID: rs.Primary.ID,
		}
		for {
			_, err := testClient.GetAccessGroup(ctx, req)
			if client.NotFound(err) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("checking deletion of access group %s: %w", req.AccessGroupID, err)
			}

			select {
			case <-ctx.Done():
				return fmt.Errorf("waiting for access group %s to be deleted: %w", req.AccessGroupID, ctx.Err())
			case <-ticker.C:
			}
		}
	}
}

func testAccResourceAccessGroup(name string) string {
	return fmt.Sprintf(`
resource "vercel_access_group" "test" {
  name = "test-acc-%[1]s"
}
`, name)
}

func testAccResourceAccessGroupUpdated(name string) string {
	return fmt.Sprintf(`
resource "vercel_access_group" "test" {
  name  = "test-acc-%[1]s-updated"
}
`, name)
}
