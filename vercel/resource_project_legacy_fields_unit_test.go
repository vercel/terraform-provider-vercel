package vercel

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

func TestProjectLegacyRegionLifecycle(t *testing.T) {
	prevRegions := _validatorServerlessFunctionRegion.regions
	_validatorServerlessFunctionRegion.regions = map[string]struct{}{"iad1": {}, "sfo1": {}, "fra1": {}}
	t.Cleanup(func() { _validatorServerlessFunctionRegion.regions = prevRegions })

	const address = "vercel_project.test"
	var mu sync.Mutex
	region := "iad1"
	var regionWrites []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch req.Method + " " + req.URL.Path {
		case "GET /v10/projects/prj_123":
		case "PATCH /v9/projects/prj_123":
			var body struct {
				ResourceConfig struct {
					FunctionDefaultRegions []string `json:"functionDefaultRegions"`
				} `json:"resourceConfig"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if regions := body.ResourceConfig.FunctionDefaultRegions; len(regions) > 0 {
				region = regions[0]
				regionWrites = append(regionWrites, region)
			}
		case "DELETE /v8/projects/prj_123":
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			t.Errorf("unexpected request: %s %s", req.Method, req.URL)
			http.NotFound(w, req)
			return
		}
		fmt.Fprintf(w, `{"id":"prj_123","name":"example","accountId":"team_123",
		  "nodeVersion":"22.x","autoAssignCustomDomains":true,"gitForkProtection":true,
		  "serverlessFunctionRegion":%[1]q,"resourceConfig":{"fluid":true,"functionDefaultRegions":[%[1]q]}}`, region)
	}))
	defer server.Close()

	config := func(settings string) string {
		return `resource "vercel_project" "test" {
  name = "example"
  node_version = "22.x"
  ` + settings + "\n}"
	}
	modern := func(region string) string {
		return config(fmt.Sprintf("resource_config = { function_default_regions = [%q] }", region))
	}
	legacy := func(region, fields string) string {
		return config(fmt.Sprintf("serverless_function_region = %q\n%s", region, fields))
	}

	regionPlan := func(region string) resource.ConfigPlanChecks {
		return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
			plancheck.ExpectKnownValue(address, tfjsonpath.New("resource_config").AtMapKey("function_default_regions"), knownvalue.SetExact([]knownvalue.Check{knownvalue.StringExact(region)})),
		}}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
			"vercel": providerserver.NewProtocol6WithError(&customAlertMockProvider{
				Provider: New(), client: client.New("test").WithBaseURL(server.URL).WithTeam(client.Team{ID: "team_123"}),
			}),
		},
		Steps: []resource.TestStep{
			{Config: modern("iad1"), ResourceName: address, ImportState: true, ImportStateId: "team_123/prj_123", ImportStatePersist: true},
			{Config: modern("iad1"), Check: resource.TestCheckNoResourceAttr(address, "serverless_function_region")},
			{Config: legacy("sfo1", ""), ConfigPlanChecks: regionPlan("sfo1"), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(address, "serverless_function_region", "sfo1"),
				resource.TestCheckTypeSetElemAttr(address, "resource_config.function_default_regions.*", "sfo1"),
			)},
			{Config: legacy("fra1", "resource_config = { fluid = true }"), ConfigPlanChecks: regionPlan("fra1"), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(address, "serverless_function_region", "fra1"),
				resource.TestCheckTypeSetElemAttr(address, "resource_config.function_default_regions.*", "fra1"),
			)},
			{Config: modern("fra1"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectKnownValue(address, tfjsonpath.New("serverless_function_region"), knownvalue.Null()),
			}}, Check: resource.TestCheckNoResourceAttr(address, "serverless_function_region")},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"sfo1", "fra1"}; !reflect.DeepEqual(regionWrites, want) {
		t.Fatalf("region writes = %v, want %v", regionWrites, want)
	}
}
