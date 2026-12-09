package vercel

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

func marketplaceTestProvider(server string) map[string]func() (tfprotov6.ProviderServer, error) {
	return map[string]func() (tfprotov6.ProviderServer, error){
		"vercel": providerserver.NewProtocol6WithError(&customAlertMockProvider{
			Provider: New(), client: client.New("test").WithBaseURL(server).WithTeam(client.Team{ID: "team_test"}),
		}),
	}
}

func TestMarketplaceTeamInstallation(t *testing.T) {
	var mu sync.Mutex
	installed, access := false, false
	installCalls, uninstallCalls := 0, 0
	const install = `{"id":"icfg_test","integrationId":"oac_neon","slug":"neon","projectSelection":"selected","installationType":"marketplace","completedAt":1796000000000}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Query().Get("teamId") != "team_test" {
			t.Errorf("missing team scope: %s", r.URL)
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v2/integrations/integration/neon", "GET /v2/integrations/integration/oac_neon":
			fmt.Fprint(w, `{"id":"oac_neon","slug":"neon","name":"Neon","isMarketplace":true,"privacyDocUri":"https://example.com/privacy"}`)
		case "POST /v2/integrations/integration/oac_neon/marketplace/install":
			installCalls++
			var req struct {
				AcceptedPolicies map[string]string `json:"acceptedPolicies"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			if len(req.AcceptedPolicies) != 2 {
				t.Errorf("wrong policies: %v", req.AcceptedPolicies)
			}
			for _, policy := range []string{"toc", "privacy"} {
				if _, err := time.Parse(time.RFC3339, req.AcceptedPolicies[policy]); err != nil {
					t.Errorf("invalid %s acceptance timestamp: %v", policy, err)
				}
			}
			installed = true
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, install)
		case "GET /v1/integrations/configuration/icfg_test/products":
			fmt.Fprint(w, `{"products":[{"id":"iap_db","slug":"database","name":"Postgres","metadataSchema":{"type":"object"}}]}`)
		case "GET /v1/integrations/integration/oac_neon/products/iap_db/plans":
			if r.URL.Query().Get("integrationConfigurationId") != "icfg_test" || r.URL.Query().Get("metadata") != `{"region":"iad1"}` {
				t.Errorf("wrong plan lookup: %s", r.URL)
			}
			fmt.Fprint(w, `{"plans":[{"id":"plan_test","name":"Free"},{"id":"plan_retired","name":"Retired","disabled":true}]}`)
		case "GET /v1/integrations/configuration/icfg_test":
			if !installed {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, install)
		case "GET /v1/integrations/configurations":
			if r.URL.Query().Get("integrationIdOrSlug") != "neon" || r.URL.Query().Get("view") != "project" {
				t.Errorf("installation query: %s", r.URL)
			}
			if !installed {
				fmt.Fprint(w, "[]")
				return
			}
			fmt.Fprintf(w, "[%s]", install)
		case "GET /v1/integrations/configuration/icfg_test/project/prj_portal":
			fmt.Fprintf(w, `{"allowed":%t}`, access)
		case "POST /v1/integrations/configuration/icfg_test/project/prj_portal":
			var req struct {
				Allowed bool `json:"allowed"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			access = req.Allowed
			fmt.Fprintf(w, `{"allowed":%t}`, access)
		case "GET /v1/storage/stores":
			if r.URL.Query().Get("integrationConfigurationId") != "icfg_test" {
				t.Errorf("unscoped resource query: %s", r.URL)
			}
			fmt.Fprint(w, `{"stores":[]}`)
		case "POST /v2/integrations/installations/icfg_test/uninstall":
			uninstallCalls++
			if access {
				t.Error("uninstalled before revoking managed access")
			}
			installed = false
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := func(privacy string) string {
		return fmt.Sprintf(`
data "vercel_marketplace_integration" "neon" {
  slug = "neon"
}
resource "vercel_marketplace_installation" "neon" {
  integration_id = data.vercel_marketplace_integration.neon.id
  accepted_policies = {
    toc = %q
    privacy = %q
  }
}
data "vercel_marketplace_installation" "neon" {
  slug = "neon"
  depends_on = [vercel_marketplace_installation.neon]
}
data "vercel_marketplace_product" "database" {
  installation_id = data.vercel_marketplace_installation.neon.id
  product = "database"
  plan_metadata_json = jsonencode({region = "iad1"})
}
resource "vercel_integration_project_access" "portal" {
  integration_id = data.vercel_marketplace_installation.neon.id
  project_id = "prj_portal"
}
`, marketplaceAddendum, privacy)
	}
	valid := cfg("https://example.com/privacy")
	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(srv.URL), Steps: []tfresource.TestStep{
		{Config: cfg("https://example.com/stale-policy"), ExpectError: regexp.MustCompile("Marketplace policy acceptance required")},
		{Config: valid, Check: tfresource.ComposeAggregateTestCheckFunc(
			tfresource.TestCheckResourceAttr("vercel_marketplace_installation.neon", "id", "icfg_test"),
			tfresource.TestCheckNoResourceAttr("vercel_marketplace_installation.neon", "accepted_policies"),
			tfresource.TestCheckResourceAttr("data.vercel_marketplace_installation.neon", "project_selection", "selected"),
			tfresource.TestCheckResourceAttr("data.vercel_marketplace_product.database", "billing_plans.plan_test", "Free"),
			tfresource.TestCheckNoResourceAttr("data.vercel_marketplace_product.database", "billing_plans.plan_retired"),
		)},
		{Config: valid, PlanOnly: true},
		{Config: valid, ResourceName: "vercel_marketplace_installation.neon", ImportState: true, ImportStateVerify: true, ImportStateId: "team_test/icfg_test"},
	}})
	mu.Lock()
	defer mu.Unlock()
	if installCalls != 1 || uninstallCalls != 1 {
		t.Fatalf("installs/uninstalls = %d/%d; want 1/1", installCalls, uninstallCalls)
	}
}

func TestMarketplaceResourceProjectConnection(t *testing.T) {
	var mu sync.Mutex
	var envs []string
	var connects, disconnects int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Query().Get("teamId") != "team_test" {
			t.Errorf("missing team scope: %s", r.URL)
		}
		const store = `{"id":"store_db","type":"integration","name":"portal-db","product":{"id":"iap_db","slug":"database","integrationConfigurationId":"icfg_test"},"secrets":{"url":"do-not-save"} }`
		connection := func() client.MarketplaceProjectConnection {
			return client.MarketplaceProjectConnection{ID: "conn_test", ProjectID: "prj_portal", Environments: envs}
		}
		readBody := func() {
			var body struct {
				ProjectID    string   `json:"projectId"`
				Environments []string `json:"envVarEnvironments"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if r.Method == "POST" && body.ProjectID != "prj_portal" {
				t.Errorf("wrong project: %s", body.ProjectID)
			}
			envs = body.Environments
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/storage/stores":
			if r.URL.Query().Get("integrationConfigurationId") != "icfg_test" {
				t.Errorf("unscoped resource lookup: %s", r.URL)
			}
			fmt.Fprintf(w, `{"stores":[%s]}`, store)
		case "GET /v1/storage/stores/store_db":
			fmt.Fprintf(w, `{"store":%s}`, store)
		case "GET /v1/storage/stores/store_db/connections":
			items := []client.MarketplaceProjectConnection{}
			if len(envs) > 0 {
				items = append(items, connection())
			}
			json.NewEncoder(w).Encode(map[string]any{"connections": items})
		case "POST /v1/integrations/installations/icfg_test/resources/store_db/connections":
			connects++
			readBody()
			w.WriteHeader(http.StatusCreated)
		case "PATCH /v1/storage/stores/store_db/connections/conn_test":
			readBody()
			json.NewEncoder(w).Encode(connection())
		case "DELETE /v1/storage/stores/store_db/connections/conn_test":
			disconnects++
			envs = nil
			w.WriteHeader(http.StatusCreated)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := func(env string) string {
		return fmt.Sprintf(`
data "vercel_marketplace_resource" "db" {
  installation_id = "icfg_test"
  name = "portal-db"
}
resource "vercel_marketplace_resource_connection" "portal" {
  resource_id = data.vercel_marketplace_resource.db.id
  project_id = "prj_portal"
  environments = [%q]
}
`, env)
	}
	prod, preview := cfg("production"), cfg("preview")
	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(srv.URL), Steps: []tfresource.TestStep{
		{Config: prod, Check: tfresource.TestCheckResourceAttr("data.vercel_marketplace_resource.db", "id", "store_db")},
		{Config: prod, PlanOnly: true},
		{Config: prod, ResourceName: "vercel_marketplace_resource_connection.portal", ImportState: true, ImportStateVerify: true, ImportStateId: "team_test/store_db/conn_test"},
		{Config: preview, Check: tfresource.TestCheckTypeSetElemAttr("vercel_marketplace_resource_connection.portal", "environments.*", "preview")},
		{Config: preview, PreConfig: func() {
			// Simulate a Dashboard disconnect. Refresh should remove the old connection and plan a new one.
			mu.Lock()
			defer mu.Unlock()
			if strings.Join(envs, ",") != "preview" {
				t.Errorf("wrong updated environments: %v", envs)
			}
			envs = nil
		}},
	}})
	mu.Lock()
	defer mu.Unlock()
	if connects != 2 || disconnects != 1 {
		t.Fatalf("connects/disconnects = %d/%d; want 2/1", connects, disconnects)
	}
}
