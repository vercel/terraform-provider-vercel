package vercel

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

func TestProjectWebAnalyticsLifecycle(t *testing.T) {
	const config = `
resource "vercel_project_web_analytics" "test" {
  project_id = "prj_123"
}
`
	const name = "vercel_project_web_analytics.test"
	var mu sync.Mutex
	var enabled bool
	var toggles []bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if got := req.URL.Query().Get("teamId"); got != "team_123" {
			t.Errorf("teamId = %q, want team_123", got)
		}
		switch req.Method + " " + req.URL.Path {
		case "GET /v10/projects/prj_123":
			fmt.Fprintf(w, `{"id":"prj_123","accountId":"team_123","features":{"webAnalytics":%t}}`, enabled)
		case "POST /web/insights/toggle":
			var body struct {
				Value *bool `json:"value"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Value == nil || req.URL.Query().Get("projectId") != "prj_123" {
				t.Errorf("invalid toggle request: %s, body %v, error %v", req.URL, body.Value, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			enabled = *body.Value
			toggles = append(toggles, enabled)
			fmt.Fprintf(w, `{"value":%t}`, enabled)
		default:
			t.Errorf("unexpected request: %s %s", req.Method, req.URL)
			http.NotFound(w, req)
		}
	}))
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
			"vercel": providerserver.NewProtocol6WithError(&customAlertMockProvider{
				Provider: New(), client: client.New("test").WithBaseURL(server.URL).WithTeam(client.Team{ID: "team_123"}),
			}),
		},
		Steps: []resource.TestStep{
			{Config: config, Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(name, "id", "prj_123"),
				resource.TestCheckResourceAttr(name, "team_id", "team_123"),
			)},
			{ResourceName: name, ImportState: true, ImportStateId: "team_123/prj_123", ImportStateVerify: true},
			{Config: config, PreConfig: func() {
				mu.Lock()
				defer mu.Unlock()
				enabled = false
			}, Check: func(*terraform.State) error {
				mu.Lock()
				defer mu.Unlock()
				if !enabled {
					return fmt.Errorf("apply did not re-enable Web Analytics after it was disabled externally")
				}
				return nil
			}},
		},
		CheckDestroy: func(*terraform.State) error {
			mu.Lock()
			defer mu.Unlock()
			if enabled || len(toggles) != 3 || !toggles[0] || !toggles[1] || toggles[2] {
				return fmt.Errorf("want enable, re-enable after drift, then disable on destroy, got %v", toggles)
			}
			return nil
		},
	})
}
