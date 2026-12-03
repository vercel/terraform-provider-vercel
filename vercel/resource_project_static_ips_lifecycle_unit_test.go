package vercel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

type staticIPsTestProject struct {
	enabled bool
	regions []string
	builds  bool
}

type projectStaticIPsTestAPI struct {
	mu             sync.Mutex
	projects       map[string]*staticIPsTestProject
	expectedTeam   string
	failAfterOptIn bool
	failRegions    bool
	networkStatus  int
	mutations      int
}

func newProjectStaticIPsTestAPI(t *testing.T) (*projectStaticIPsTestAPI, *client.Client) {
	t.Helper()
	a := &projectStaticIPsTestAPI{
		projects: map[string]*staticIPsTestProject{
			"prj_123": {},
			"prj_456": {},
		},
		expectedTeam: "team_123",
	}
	networks := map[string]string{
		"sn-prj_123-iad1": `{"region":"iad1","egressIpAddresses":["203.0.113.1"]}`,
		"sn-prj_123-sfo1": `{"region":"sfo1","egressIpAddresses":["203.0.113.1"]}`,
		"sn-prj_456-iad1": `{"region":"iad1","egressIpAddresses":["198.51.100.1"]}`,
		"sn-prj_456-sfo1": `{"region":"sfo1","egressIpAddresses":["198.51.100.1"]}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if req.URL.Query().Get("teamId") != a.expectedTeam {
			t.Errorf("unexpected team: %s", req.URL)
		}
		if req.Method != http.MethodGet {
			a.mutations++
		}
		if req.Method == http.MethodGet && strings.HasPrefix(req.URL.Path, "/v1/connect/networks/") {
			if a.networkStatus != 0 {
				w.WriteHeader(a.networkStatus)
				fmt.Fprint(w, `{"error":{"code":"network_error","message":"Network unavailable"}}`)
				return
			}
			body, ok := networks[strings.TrimPrefix(req.URL.Path, "/v1/connect/networks/")]
			if !ok {
				t.Errorf("unexpected network: %s", req.URL)
				http.NotFound(w, req)
				return
			}
			fmt.Fprint(w, body)
			return
		}
		parts := strings.Split(strings.Trim(req.URL.Path, "/"), "/")
		if len(parts) < 3 || parts[1] != "projects" || a.projects[parts[2]] == nil {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":{"code":"not_found","message":"Project not found"}}`)
			return
		}
		id := parts[2]
		p := a.projects[id]
		links := func() []client.ProjectConnectConfiguration {
			out := []client.ProjectConnectConfiguration{}
			for _, region := range p.regions {
				out = append(out, client.ProjectConnectConfiguration{ConnectConfigurationID: "sn-" + id + "-" + region, Region: &region, EnvID: "production", BuildsEnabled: p.builds})
			}
			return out
		}
		switch {
		case req.Method == http.MethodPatch && req.URL.Path == "/v1/projects/"+id+"/shared-connect-links":
			var body struct {
				Regions *[]string `json:"regions"`
				Builds  *bool     `json:"builds"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			regions := p.regions
			if body.Regions != nil {
				regions = *body.Regions
			}
			if body.Builds != nil && *body.Builds && len(regions) > 1 {
				t.Error("enabled builds without choosing a single region")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if body.Regions != nil {
				if a.failRegions && len(*body.Regions) > 0 {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, `{"error":{"code":"invalid_dcs","message":"Region update failed"}}`)
					return
				}
				if p.builds && (body.Builds == nil || *body.Builds) && len(p.regions) > 0 && !slices.Contains(regions, p.regions[0]) {
					t.Error("removed the build region without disabling builds")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				p.regions = regions
			}
			if body.Builds != nil {
				p.builds = *body.Builds
			}
			_ = json.NewEncoder(w).Encode(links())
			return
		case req.Method == http.MethodPatch && req.URL.Path == "/v9/projects/"+id:
			var body struct {
				StaticIPs struct {
					Enabled bool `json:"enabled"`
				} `json:"staticIps"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			p.enabled = body.StaticIPs.Enabled
			if p.enabled && a.failAfterOptIn {
				w.WriteHeader(http.StatusInternalServerError)
				fmt.Fprint(w, `{"error":{"code":"internal_error","message":"Post-commit event publication failed"}}`)
				return
			}
		case req.Method == http.MethodGet && req.URL.Path == "/v9/projects/"+id:
		default:
			t.Errorf("unexpected request: %s %s", req.Method, req.URL)
			http.NotFound(w, req)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "staticIps": map[string]any{"enabled": p.enabled}, "connectConfigurations": links()})
	}))
	t.Cleanup(server.Close)
	return a, client.New("test").WithBaseURL(server.URL).WithTeam(client.Team{ID: "team_123"})
}

type projectStaticIPsTestProvider struct {
	provider.Provider
	client *client.Client
}

func (p *projectStaticIPsTestProvider) Configure(_ context.Context, _ provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	resp.ResourceData = p.client
	resp.DataSourceData = p.client
}

func projectStaticIPsTestFactories(c *client.Client) map[string]func() (tfprotov6.ProviderServer, error) {
	return map[string]func() (tfprotov6.ProviderServer, error){
		"vercel": providerserver.NewProtocol6WithError(&projectStaticIPsTestProvider{Provider: New(), client: c}),
	}
}

func projectStaticIPsTestConfig(id, regions string, builds bool) string {
	return fmt.Sprintf(`resource "vercel_project_static_ips" "test" {
 project_id = %q
 regions = %s
 builds = %t
}`, id, regions, builds)
}

func (a *projectStaticIPsTestAPI) checkDestroy(_ *terraform.State) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, p := range a.projects {
		if p.enabled || len(p.regions) != 0 {
			return fmt.Errorf("%s left enabled or connected", id)
		}
	}
	return nil
}

func TestProjectStaticIPsLifecycle(t *testing.T) {
	a, c := newProjectStaticIPsTestAPI(t)
	first := projectStaticIPsTestConfig("prj_123", `["iad1"]`, false)
	last := projectStaticIPsTestConfig("prj_456", `["iad1","sfo1"]`, false)
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: projectStaticIPsTestFactories(c),
		Steps: []tfresource.TestStep{
			{Config: first},
			{Config: first, PlanOnly: true},
			{Config: projectStaticIPsTestConfig("prj_123", `["iad1"]`, true)},
			{Config: projectStaticIPsTestConfig("prj_123", `["sfo1"]`, true)},
			{Config: projectStaticIPsTestConfig("prj_123", `["iad1","sfo1"]`, false)},
			{Config: last, Check: tfresource.TestCheckResourceAttr("vercel_project_static_ips.test", "ip_addresses.iad1.0", "198.51.100.1")},
			{ResourceName: "vercel_project_static_ips.test", ImportState: true, ImportStateVerify: true, ImportStateId: "team_123/prj_456"},
			{Config: last, PlanOnly: true},
		},
		CheckDestroy: a.checkDestroy,
	})
}

func TestProjectStaticIPsDestroyAfterCreateFailure(t *testing.T) {
	for _, stage := range []string{"opt-in", "regions"} {
		t.Run(stage, func(t *testing.T) {
			a, c := newProjectStaticIPsTestAPI(t)
			a.failAfterOptIn = stage == "opt-in"
			a.failRegions = stage == "regions"
			config := projectStaticIPsTestConfig("prj_123", `["iad1"]`, false)
			tfresource.UnitTest(t, tfresource.TestCase{
				ProtoV6ProviderFactories: projectStaticIPsTestFactories(c),
				Steps: []tfresource.TestStep{
					{Config: config, ExpectError: regexp.MustCompile("Error (enabling|configuring) Project Static IPs")},
					{Config: config, Destroy: true, PreConfig: func() {
						a.mu.Lock()
						defer a.mu.Unlock()
						if !a.projects["prj_123"].enabled {
							t.Error("test did not leave a billed opt-in to clean up")
						}
					}},
				},
				CheckDestroy: a.checkDestroy,
			})
		})
	}
}

func TestProjectStaticIPsDestroyWithMissingNetwork(t *testing.T) {
	a, c := newProjectStaticIPsTestAPI(t)
	config := projectStaticIPsTestConfig("prj_123", `["iad1"]`, true)
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: projectStaticIPsTestFactories(c),
		Steps: []tfresource.TestStep{
			{Config: config},
			{Config: config, Destroy: true, PreConfig: func() {
				a.mu.Lock()
				defer a.mu.Unlock()
				a.networkStatus = http.StatusNotFound
			}},
		},
		CheckDestroy: a.checkDestroy,
	})
}

func projectStaticIPsTestPlan(t *testing.T, regions types.Set, builds types.Bool) tfsdk.Plan {
	t.Helper()
	ctx := context.Background()
	var response resource.SchemaResponse
	newProjectStaticIPsResource().Schema(ctx, resource.SchemaRequest{}, &response)
	plan := tfsdk.Plan{Schema: response.Schema}
	diags := plan.Set(ctx, ProjectStaticIPs{
		ID: types.StringUnknown(), ProjectID: types.StringValue("prj_123"), TeamID: types.StringUnknown(),
		Regions: regions, Builds: builds, IPAddresses: types.MapUnknown(types.ListType{ElemType: types.StringType}),
	})
	if diags.HasError() {
		t.Fatal(diags)
	}
	return plan
}

func staticIPsTestRegions(regions ...string) types.Set {
	values := make([]attr.Value, 0, len(regions))
	for _, region := range regions {
		values = append(values, types.StringValue(region))
	}
	return types.SetValueMust(types.StringType, values)
}

func TestProjectStaticIPsInvalidApplyDoesNotMutate(t *testing.T) {
	for _, tc := range []struct {
		name    string
		regions types.Set
		builds  bool
	}{
		{name: "null element", regions: types.SetValueMust(types.StringType, []attr.Value{types.StringNull()})},
		{name: "empty region", regions: staticIPsTestRegions("")},
		{name: "builds in multiple regions", regions: staticIPsTestRegions("iad1", "sfo1"), builds: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, c := newProjectStaticIPsTestAPI(t)
			plan := projectStaticIPsTestPlan(t, tc.regions, types.BoolValue(tc.builds))
			r := &projectStaticIPsResource{client: c}
			create := resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema}}
			r.Create(context.Background(), resource.CreateRequest{Plan: plan}, &create)
			if !create.Diagnostics.HasError() || !create.State.Raw.IsNull() {
				t.Fatalf("invalid create should fail before recording state: %v", create.Diagnostics)
			}
			update := resource.UpdateResponse{State: tfsdk.State{Schema: plan.Schema}}
			r.Update(context.Background(), resource.UpdateRequest{Plan: plan}, &update)
			if !update.Diagnostics.HasError() {
				t.Fatal("invalid update was accepted")
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.mutations != 0 {
				t.Fatalf("invalid apply made %d API mutations", a.mutations)
			}
		})
	}
}
