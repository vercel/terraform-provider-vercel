package vercel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

type oauthAppMockAPI struct {
	mu       sync.Mutex
	app      map[string]any
	secrets  []map[string]any
	public   bool
	requests []string
}

func (a *oauthAppMockAPI) log() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.requests...)
}

func newOAuthAppMockAPI(t *testing.T) (*oauthAppMockAPI, *httptest.Server) {
	api := &oauthAppMockAPI{}
	notFound := func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":{"code":"not_found","message":"Not found."}}`)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api.mu.Lock()
		defer api.mu.Unlock()
		route := r.Method + " " + r.URL.Path
		api.requests = append(api.requests, route)
		if r.URL.Query().Get("teamId") != "team_1" {
			t.Errorf("unexpected team scope: %s", r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		switch route {
		case "POST /v1/apps":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			api.app = map[string]any{"id": "cl_1", "clientId": "cl_1", "teamId": "team_1", "scopes": []string{"openid"}}
			for key, value := range body {
				api.app[key] = value
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(api.app)
		case "GET /v1/apps/cl_1":
			if api.app == nil {
				notFound(w)
				return
			}
			if api.public {
				_ = json.NewEncoder(w).Encode(map[string]any{"id": "cl_1", "name": api.app["name"], "slug": api.app["slug"], "team": map[string]any{"id": "team_1"}})
				return
			}
			app := map[string]any{"clientSecrets": api.secrets}
			for key, value := range api.app {
				app[key] = value
			}
			_ = json.NewEncoder(w).Encode(app)
		case "PATCH /v1/apps/cl_1":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			for key, value := range body {
				api.app[key] = value
			}
			_ = json.NewEncoder(w).Encode(api.app)
		case "DELETE /v1/apps/cl_1":
			if api.app == nil {
				notFound(w)
				return
			}
			api.app = nil
			w.WriteHeader(http.StatusNoContent)
		case "POST /v1/apps/cl_1/secrets":
			id := fmt.Sprintf("sec_%d", len(api.secrets)+1)
			last4 := fmt.Sprintf("%04d", len(api.secrets)+1)
			api.secrets = append(api.secrets, map[string]any{"id": id, "lastFourChars": last4})
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "appId": "cl_1", "clientId": "cl_1", "clientSecret": "secret" + last4, "lastFourChars": last4})
		default:
			for i, secret := range api.secrets {
				if route == "DELETE /v1/apps/cl_1/secrets/"+secret["id"].(string) {
					api.secrets = append(api.secrets[:i], api.secrets[i+1:]...)
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
			if r.Method == http.MethodDelete {
				notFound(w)
				return
			}
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			http.Error(w, "unexpected request", http.StatusBadRequest)
		}
	}))
	return api, server
}

func oauthAppTestClient(server *httptest.Server) *client.Client {
	return client.New("TOKEN").WithBaseURL(server.URL).WithTeam(client.Team{ID: "team_1"})
}

const oauthAppUnitConfig = `
terraform {
  required_providers {
    vercel = { source = "vercel/vercel" }
  }
}

resource "vercel_oauth_app" "test" {
  name = "My App"
  slug = "my-app"
}

resource "vercel_oauth_app_client_secret" "test" {
  oauth_app_id = vercel_oauth_app.test.id
}
`

func TestOAuthAppV1RoutesLifecycle(t *testing.T) {
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vercel")
	api, server := newOAuthAppMockAPI(t)
	defer server.Close()
	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: oidcFederationPolicyFactories(server), Steps: []tfresource.TestStep{
		{
			Config: oauthAppUnitConfig,
			Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("vercel_oauth_app.test", "id", "cl_1"),
				tfresource.TestCheckResourceAttr("vercel_oauth_app.test", "team_id", "team_1"),
				tfresource.TestCheckResourceAttr("vercel_oauth_app_client_secret.test", "id", "sec_1"),
				tfresource.TestCheckResourceAttr("vercel_oauth_app_client_secret.test", "team_id", "team_1"),
				tfresource.TestCheckResourceAttr("vercel_oauth_app_client_secret.test", "last_four_chars", "0001"),
				tfresource.TestCheckResourceAttr("vercel_oauth_app_client_secret.test", "client_secret", "secret0001"),
			),
		},
		{ResourceName: "vercel_oauth_app.test", ImportState: true, ImportStateId: "team_1/cl_1", ImportStateVerify: true},
	}})

	var sawSecretDelete, sawAppDelete bool
	for _, request := range api.log() {
		sawSecretDelete = sawSecretDelete || request == "DELETE /v1/apps/cl_1/secrets/sec_1"
		sawAppDelete = sawAppDelete || request == "DELETE /v1/apps/cl_1"
	}
	if !sawSecretDelete || !sawAppDelete {
		t.Errorf("expected secret and app deletes by id, got %v", api.log())
	}
}

func TestOAuthAppPublicProfileIsAnError(t *testing.T) {
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vercel")
	api, server := newOAuthAppMockAPI(t)
	defer server.Close()
	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: oidcFederationPolicyFactories(server), Steps: []tfresource.TestStep{
		{Config: oauthAppUnitConfig},
		{
			PreConfig: func() {
				api.mu.Lock()
				defer api.mu.Unlock()
				api.public = true
			},
			Config:      oauthAppUnitConfig,
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`does not have permission to read OAuth App cl_1`),
		},
		{
			PreConfig: func() {
				api.mu.Lock()
				defer api.mu.Unlock()
				api.public = false
			},
			Config: oauthAppUnitConfig,
		},
	}})
}

func deleteOAuthAppClientSecretFromState(t *testing.T, c *client.Client, state OAuthAppClientSecret) {
	t.Helper()
	ctx := context.Background()
	r := &oauthAppClientSecretResource{client: c}
	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	tfState := tfsdk.State{Schema: schemaResp.Schema}
	if diags := tfState.Set(ctx, state); diags.HasError() {
		t.Fatal(diags)
	}
	var resp resource.DeleteResponse
	r.Delete(ctx, resource.DeleteRequest{State: tfState}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
}

func TestOAuthAppClientSecretDeleteResolvesFallbackID(t *testing.T) {
	for name, tc := range map[string]struct {
		id         string
		lastFour   string
		wantDelete string
	}{
		"fallback id":           {"cl_1/0002", "0002", "DELETE /v1/apps/cl_1/secrets/sec_2"},
		"empty id":              {"", "0002", "DELETE /v1/apps/cl_1/secrets/sec_2"},
		"real id":               {"sec_1", "0001", "DELETE /v1/apps/cl_1/secrets/sec_1"},
		"fallback id, no match": {"cl_1/9999", "9999", ""},
	} {
		t.Run(name, func(t *testing.T) {
			api, server := newOAuthAppMockAPI(t)
			defer server.Close()
			api.app = map[string]any{"id": "cl_1", "clientId": "cl_1", "teamId": "team_1"}
			api.secrets = []map[string]any{{"id": "sec_1", "lastFourChars": "0001"}, {"id": "sec_2", "lastFourChars": "0002"}}

			deleteOAuthAppClientSecretFromState(t, oauthAppTestClient(server), OAuthAppClientSecret{
				ID:            types.StringValue(tc.id),
				OAuthAppID:    types.StringValue("cl_1"),
				TeamID:        types.StringValue("team_1"),
				ClientSecret:  types.StringValue("secret" + tc.lastFour),
				LastFourChars: types.StringValue(tc.lastFour),
			})

			var deletes []string
			for _, request := range api.log() {
				if strings.HasPrefix(request, "DELETE ") {
					deletes = append(deletes, request)
				}
			}
			if tc.wantDelete == "" {
				if len(deletes) != 0 {
					t.Fatalf("deletes = %v, want none", deletes)
				}
				return
			}
			if len(deletes) != 1 || deletes[0] != tc.wantDelete {
				t.Fatalf("deletes = %v, want [%s]", deletes, tc.wantDelete)
			}
		})
	}
}

func TestOAuthAppClientSecretDeleteAlreadyGone(t *testing.T) {
	api, server := newOAuthAppMockAPI(t)
	defer server.Close()
	api.app = map[string]any{"id": "cl_1", "clientId": "cl_1", "teamId": "team_1"}

	deleteOAuthAppClientSecretFromState(t, oauthAppTestClient(server), OAuthAppClientSecret{
		ID:            types.StringValue("sec_gone"),
		OAuthAppID:    types.StringValue("cl_1"),
		TeamID:        types.StringValue("team_1"),
		ClientSecret:  types.StringValue("secret0001"),
		LastFourChars: types.StringValue("0001"),
	})
}
