package vercel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

func TestProjectDeployHooksConversion(t *testing.T) {
	ctx := context.Background()
	empty := types.SetValueMust(deployHookType, []attr.Value{})
	null := types.SetNull(deployHookType)
	hook := types.ObjectValueMust(deployHookType.AttrTypes, map[string]attr.Value{
		"name": types.StringValue("example"), "ref": types.StringValue("main"),
		"id": types.StringValue("hook_123"), "url": types.StringValue("https://example.com/hook"),
	})
	populated := types.SetValueMust(deployHookType, []attr.Value{hook})
	for _, api := range []struct {
		name, field string
		hooks       types.Set
	}{
		{"omitted", "", empty},
		{"null", `,"deployHooks":null`, empty},
		{"empty", `,"deployHooks":[]`, empty},
		{"populated", `,"deployHooks":[{"name":"example","ref":"main","id":"hook_123","url":"https://example.com/hook"}]`, populated},
	} {
		for _, configured := range []struct {
			name  string
			hooks types.Set
		}{
			{"null", null}, {"empty", empty}, {"populated", populated}, {"unknown", types.SetUnknown(deployHookType)},
		} {
			t.Run(api.name+"/"+configured.name, func(t *testing.T) {
				plan := nullProject
				plan.GitRepository = types.ObjectValueMust(gitRepositoryAttrType.AttrTypes, map[string]attr.Value{
					"type": types.StringValue("github"), "repo": types.StringValue("vercel/example"),
					"production_branch": types.StringNull(), "deploy_hooks": configured.hooks,
				})
				var response client.ProjectResponse
				if err := json.Unmarshal([]byte(`{"id":"prj_123","link":{"type":"github","org":"vercel","repo":"example"`+api.field+`}}`), &response); err != nil {
					t.Fatal(err)
				}
				result, err := convertResponseToProject(ctx, response, plan, nil)
				if err != nil {
					t.Fatal(err)
				}
				git, diags := result.gitRepository(ctx)
				if diags.HasError() {
					t.Fatal(diags)
				}
				want := api.hooks
				if configured.hooks.IsNull() {
					want = null
				}
				if !git.DeployHooks.Equal(want) {
					t.Fatalf("deploy_hooks = %s, want %s", git.DeployHooks, want)
				}
			})
		}
	}
}

func TestProjectDeployHooksLifecycle(t *testing.T) {
	for _, noHooks := range []struct{ name, field string }{
		{"omitted", ""}, {"null", `,"deployHooks":null`}, {"empty", `,"deployHooks":[]`},
	} {
		for _, imported := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/import=%t", noHooks.name, imported), func(t *testing.T) {
				hasHook := false
				creates, deletes := 0, 0
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					switch req.Method + " " + req.URL.Path {
					case "POST /v8/projects", "GET /v10/projects/prj_123", "PATCH /v9/projects/prj_123/branch", "PATCH /v9/projects/prj_123":
					case "POST /v2/projects/prj_123/deploy-hooks":
						creates++
						hasHook = true
					case "DELETE /v2/projects/prj_123/deploy-hooks/hook_123":
						deletes++
						hasHook = false
						w.WriteHeader(http.StatusNoContent)
						return
					case "DELETE /v8/projects/prj_123":
						w.WriteHeader(http.StatusNoContent)
						return
					default:
						t.Errorf("unexpected request: %s %s", req.Method, req.URL)
						http.NotFound(w, req)
						return
					}
					hooks := noHooks.field
					if hasHook {
						hooks = `,"deployHooks":[{"name":"example","ref":"main","id":"hook_123","url":"https://example.com/hook"}]`
					}
					fmt.Fprintf(w, `{"id":"prj_123","name":"example","accountId":"team_123","nodeVersion":"22.x","autoAssignCustomDomains":true,"gitForkProtection":true,"enableAffectedProjectsDeployments":false,"link":{"type":"github","org":"vercel","repo":"example","productionBranch":"main"%s}}`, hooks)
				}))
				defer server.Close()
				factories := map[string]func() (tfprotov6.ProviderServer, error){
					"vercel": providerserver.NewProtocol6WithError(&customAlertMockProvider{
						Provider: New(), client: client.New("test").WithBaseURL(server.URL).WithTeam(client.Team{ID: "team_123"}),
					}),
				}
				config := func(hooks string) string {
					return fmt.Sprintf(`resource "vercel_project" "test" {
 name = "example"
 node_version = "22.x"
 git_repository = {
  type = "github"
  repo = "vercel/example"
  production_branch = "main"
  %s
 }
}`, hooks)
				}
				empty := config("deploy_hooks = []")
				first := tfresource.TestStep{Config: empty}
				if imported {
					first = tfresource.TestStep{Config: config(""), ResourceName: "vercel_project.test", ImportState: true, ImportStateId: "team_123/prj_123", ImportStatePersist: true}
				}
				tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: factories, Steps: []tfresource.TestStep{
					first,
					{Config: empty, Check: tfresource.TestCheckResourceAttr("vercel_project.test", "git_repository.deploy_hooks.#", "0")},
					{Config: empty, PlanOnly: true},
					{Config: config(`deploy_hooks = [{name = "example", ref = "main"}]`), Check: tfresource.ComposeTestCheckFunc(
						tfresource.TestCheckResourceAttr("vercel_project.test", "git_repository.deploy_hooks.#", "1"),
						tfresource.TestCheckTypeSetElemNestedAttrs("vercel_project.test", "git_repository.deploy_hooks.*", map[string]string{"name": "example", "ref": "main", "id": "hook_123", "url": "https://example.com/hook"}),
					)},
					{Config: empty, Check: tfresource.TestCheckResourceAttr("vercel_project.test", "git_repository.deploy_hooks.#", "0")},
					{Config: empty, PlanOnly: true},
					{Config: config("deploy_hooks = null")},
					{Config: config(""), PlanOnly: true},
				}})
				if creates != 1 || deletes != 1 {
					t.Fatalf("hook creates/deletes = %d/%d, want 1/1", creates, deletes)
				}
			})
		}
	}
}
