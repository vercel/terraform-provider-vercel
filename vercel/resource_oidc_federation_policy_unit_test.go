package vercel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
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

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

type oidcFederationPolicyMockProvider struct {
	provider.Provider
	client *client.Client
}

func (p *oidcFederationPolicyMockProvider) Configure(_ context.Context, _ provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	resp.ResourceData = p.client
}

func oidcFederationPolicyAPI(t *testing.T) (*httptest.Server, func() (created, updated, deleted map[string]any), func()) {
	var mu sync.Mutex
	var policy, created, updated map[string]any
	deleted := map[string]any{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Query().Get("teamId") != "team_1" {
			t.Errorf("unexpected team scope: %s", r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/oidc-policies":
			if err := json.NewDecoder(r.Body).Decode(&created); err != nil {
				t.Error(err)
			}
			policy = map[string]any{"policyId": "pol_1", "teamId": "team_1"}
			for key, value := range created {
				policy[key] = value
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(policy)
		case "GET /v1/oidc-policies/pol_1":
			if policy == nil {
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"error":{"code":"not_found","message":"Policy not found."}}`)
				return
			}
			_ = json.NewEncoder(w).Encode(policy)
		case "PATCH /v1/oidc-policies/pol_1":
			if err := json.NewDecoder(r.Body).Decode(&updated); err != nil {
				t.Error(err)
			}
			for key, value := range updated {
				policy[key] = value
			}
			_ = json.NewEncoder(w).Encode(policy)
		case "DELETE /v1/oidc-policies/pol_1":
			if policy == nil {
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"error":{"code":"not_found","message":"Policy not found."}}`)
				return
			}
			deleted = policy
			policy = nil
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			http.Error(w, "unexpected request", 400)
		}
	}))
	return server, func() (map[string]any, map[string]any, map[string]any) {
			mu.Lock()
			defer mu.Unlock()
			return created, updated, deleted
		}, func() {
			mu.Lock()
			defer mu.Unlock()
			policy = nil
		}
}

func oidcFederationPolicyFactories(server *httptest.Server) map[string]func() (tfprotov6.ProviderServer, error) {
	return map[string]func() (tfprotov6.ProviderServer, error){"vercel": providerserver.NewProtocol6WithError(&oidcFederationPolicyMockProvider{
		Provider: New(), client: client.New("TOKEN").WithBaseURL(server.URL).WithTeam(client.Team{ID: "team_1"}),
	})}
}

func oidcFederationPolicyConfig(clientName, name, access string) string {
	return fmt.Sprintf(`
terraform {
  required_providers {
    vercel = { source = "vercel/vercel" }
  }
}

resource "vercel_oidc_federation_policy" "test" {
  name       = %[2]q
  client     = %[1]q
  issuer_url = "https://token.actions.githubusercontent.com"

  claims = [
    {
      name   = "aud"
      values = [{ value = "https://github.com/acme" }]
    },
    {
      name   = "repository"
      values = [{ value = "acme/widgets" }]
    }
  ]

  %[3]s

  resources = {
    project_ids = ["prj_1"]
  }
}
`, clientName, name, access)
}

func TestOIDCFederationPolicyVCRLifecycle(t *testing.T) {
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vercel")
	server, requests, _ := oidcFederationPolicyAPI(t)
	defer server.Close()
	const resourceName = "vercel_oidc_federation_policy.test"
	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: oidcFederationPolicyFactories(server), Steps: []tfresource.TestStep{
		{
			Config: oidcFederationPolicyConfig("vcr", "Push images", `permissions = ["read-write:vcr"]`),
			Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr(resourceName, "id", "pol_1"),
				tfresource.TestCheckResourceAttr(resourceName, "team_id", "team_1"),
				tfresource.TestCheckTypeSetElemAttr(resourceName, "resources.project_ids.*", "prj_1"),
				tfresource.TestCheckResourceAttr(resourceName, "client", "vcr"),
				tfresource.TestCheckTypeSetElemAttr(resourceName, "permissions.*", "read-write:vcr"),
				tfresource.TestCheckNoResourceAttr(resourceName, "commands"),
			),
		},
		{
			Config: oidcFederationPolicyConfig("vcr", "Pull images", `permissions = ["read:vcr"]`),
			Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr(resourceName, "client", "vcr"),
				tfresource.TestCheckTypeSetElemAttr(resourceName, "permissions.*", "read:vcr"),
			),
		},
		{ResourceName: resourceName, ImportState: true, ImportStateId: "team_1/pol_1", ImportStateVerify: true},
		{ResourceName: resourceName, ImportState: true, ImportStateId: "pol_1", ImportStateVerify: true},
	}})

	created, updated, deleted := requests()
	if created["clientId"] != "cl_inrfNy8noLlhRrGbPEm0z47woXNcJVZ0" {
		t.Errorf("created with client ID %v", created["clientId"])
	}
	if _, ok := created["commands"]; ok {
		t.Errorf("created with commands: %#v", created)
	}
	if fmt.Sprint(created["permissions"]) != "[read-write:vcr]" || fmt.Sprint(updated["permissions"]) != "[read:vcr]" || updated["name"] != "Pull images" {
		t.Errorf("unexpected create %#v or update %#v", created, updated)
	}
	if deleted["policyId"] != "pol_1" {
		t.Errorf("the policy wasn't deleted: %#v", deleted)
	}
}

func TestOIDCFederationPolicyRemovedOutsideTerraform(t *testing.T) {
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vercel")
	server, _, drop := oidcFederationPolicyAPI(t)
	defer server.Close()
	config := oidcFederationPolicyConfig("vcr", "Push images", `permissions = ["read-write:vcr"]`)
	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: oidcFederationPolicyFactories(server), Steps: []tfresource.TestStep{
		{Config: config},
		{
			PreConfig:          drop,
			Config:             config,
			PlanOnly:           true,
			ExpectNonEmptyPlan: true,
		},
	}})
}

func TestOIDCFederationPolicyVCRValidation(t *testing.T) {
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vercel")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("invalid configuration reached the API: %s %s", r.Method, r.URL)
		http.Error(w, "unexpected request", http.StatusBadRequest)
	}))
	defer server.Close()
	for name, tc := range map[string]struct {
		access string
		err    string
	}{
		"wildcard":                 {`permissions = ["*"]`, `not\s+"\*"`},
		"another app's permission": {`permissions = ["read-write:remote-cache"]`, `not\s+"read-write:remote-cache"`},
		"a permission beside one":  {`permissions = ["read:vcr", "read-write:project"]`, `not\s+"read-write:project"`},
		"commands":                 {`commands = ["deploy"]`, `The VCR client does not support commands`},
	} {
		t.Run(name, func(t *testing.T) {
			tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: oidcFederationPolicyFactories(server), Steps: []tfresource.TestStep{{
				Config:      oidcFederationPolicyConfig("vcr", "Push images", tc.access),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(tc.err),
			}}})
		})
	}
}

func TestOIDCFederationPolicyOtherClientsKeepTheirRules(t *testing.T) {
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vercel")
	server, _, _ := oidcFederationPolicyAPI(t)
	defer server.Close()
	for _, tc := range []struct{ clientName, access string }{
		{"turborepo", `permissions = ["*"]`},
		{"vercel", `permissions = ["*"]`},
		{"vercel", `commands = ["deploy"]`},
	} {
		t.Run(tc.clientName+" "+tc.access, func(t *testing.T) {
			tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: oidcFederationPolicyFactories(server), Steps: []tfresource.TestStep{{
				Config:             oidcFederationPolicyConfig(tc.clientName, "Other client", tc.access),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			}}})
		})
	}
}

func TestOIDCFederationPolicyVCRUnknownConfig(t *testing.T) {
	ctx := context.Background()
	r := newOIDCFederationPolicyResource().(*oidcFederationPolicyResource)
	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	for _, tc := range []struct {
		name        string
		client      types.String
		permissions types.Set
		commands    types.Set
		wantError   bool
	}{
		{"unknown client", types.StringUnknown(), types.SetValueMust(types.StringType, []attr.Value{types.StringValue("*")}), types.SetNull(types.StringType), false},
		{"unknown permissions", types.StringValue("vcr"), types.SetUnknown(types.StringType), types.SetNull(types.StringType), false},
		{"unknown permission element", types.StringValue("vcr"), types.SetValueMust(types.StringType, []attr.Value{types.StringUnknown()}), types.SetNull(types.StringType), false},
		{"known invalid beside unknown", types.StringValue("vcr"), types.SetValueMust(types.StringType, []attr.Value{types.StringUnknown(), types.StringValue("*")}), types.SetNull(types.StringType), true},
		{"unknown commands", types.StringValue("vcr"), types.SetNull(types.StringType), types.SetUnknown(types.StringType), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := tfsdk.Plan{Schema: schemaResp.Schema}
			if diags := plan.Set(ctx, oidcFederationPolicyModel{
				Client: tc.client, Permissions: tc.permissions, Commands: tc.commands,
			}); diags.HasError() {
				t.Fatal(diags)
			}
			var resp resource.ValidateConfigResponse
			r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: schemaResp.Schema, Raw: plan.Raw}}, &resp)
			if resp.Diagnostics.HasError() != tc.wantError {
				t.Fatalf("diagnostics = %v, want error %v", resp.Diagnostics, tc.wantError)
			}
		})
	}
}
