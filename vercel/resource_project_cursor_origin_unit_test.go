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

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

func TestProjectCursorOriginLifecycle(t *testing.T) {
	const existing = "example-workspace/first"
	linkedRepo, productionBranch, buildCommand := "", "", ""
	links, unlinks, branchUpdates := 0, 0, 0
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		var body struct {
			GitRepository client.GitRepository `json:"gitRepository"`
			Type          string               `json:"type"`
			Repo          string               `json:"repo"`
			Branch        string               `json:"branch"`
			BuildCommand  string               `json:"buildCommand"`
		}
		if req.Method == http.MethodPost || req.Method == http.MethodPatch {
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Errorf("decode %s %s: %v", req.Method, req.URL, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
		link := func(kind, repo string) {
			if kind != "cursor-origin" || !strings.HasPrefix(repo, "example-workspace/") {
				t.Errorf("unexpected link request: %s %s", kind, repo)
			}
			if linkedRepo != "" && linkedRepo != repo {
				t.Errorf("attempted to link %q while %q was still linked", repo, linkedRepo)
			}
			if linkedRepo != repo {
				linkedRepo = repo
				productionBranch = "main"
				if repo == "example-workspace/second" {
					productionBranch = "trunk"
				}
			}
		}
		switch req.Method + " " + req.URL.Path {
		case "POST /v8/projects":
			if body.GitRepository.Repo != "" {
				link(body.GitRepository.Type, body.GitRepository.Repo)
			}
		case "GET /v10/projects/prj_123":
		case "PATCH /v9/projects/prj_123":
			buildCommand = body.BuildCommand
		case "POST /v9/projects/prj_123/link":
			links++
			link(body.Type, body.Repo)
		case "DELETE /v9/projects/prj_123/link":
			unlinks++
			linkedRepo = ""
		case "PATCH /v9/projects/prj_123/branch":
			branchUpdates++
			productionBranch = body.Branch
		case "DELETE /v8/projects/prj_123":
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			t.Errorf("unexpected request: %s %s", req.Method, req.URL)
			http.NotFound(w, req)
			return
		}
		project := map[string]any{
			"id": "prj_123", "name": "example", "accountId": "team_123", "nodeVersion": "22.x",
			"autoAssignCustomDomains": true, "gitForkProtection": true, "enableAffectedProjectsDeployments": false,
		}
		if buildCommand != "" {
			project["buildCommand"] = buildCommand
		}
		if linkedRepo != "" {
			owner, repo, _ := strings.Cut(linkedRepo, "/")
			project["link"] = map[string]any{
				"type": "cursor-origin", "owner": owner, "repo": repo, "repoId": "r_123",
				"ownerId": "ns_123", "productionBranch": productionBranch,
			}
		}
		if err := json.NewEncoder(w).Encode(project); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	factories := map[string]func() (tfprotov6.ProviderServer, error){
		"vercel": providerserver.NewProtocol6WithError(&customAlertMockProvider{
			Provider: New(), client: client.New("test").WithBaseURL(server.URL).WithTeam(client.Team{ID: "team_123"}),
		}),
	}
	config := func(repo, branch, build string) string {
		args := ""
		if build != "" {
			args += fmt.Sprintf("build_command = %q\n", build)
		}
		if repo != "" {
			args += fmt.Sprintf("git_repository = {\n type = \"cursor-origin\"\n repo = %q\n", repo)
			if branch != "" {
				args += fmt.Sprintf("production_branch = %q\n", branch)
			}
			args += "}\n"
		}
		return fmt.Sprintf("resource \"vercel_project\" \"test\" {\n name = \"example\"\n node_version = \"22.x\"\n %s}", args)
	}
	const address = "vercel_project.test"
	checkLink := func(repo, branch string) tfresource.TestCheckFunc {
		return tfresource.ComposeTestCheckFunc(
			tfresource.TestCheckResourceAttr(address, "git_repository.type", "cursor-origin"),
			tfresource.TestCheckResourceAttr(address, "git_repository.repo", repo),
			tfresource.TestCheckResourceAttr(address, "git_repository.production_branch", branch),
		)
	}
	noRepo := config("", "", "")
	unmanaged := config("", "", "pnpm build")
	managed := config(existing, "", "pnpm build")
	second := config("example-workspace/second", "", "pnpm build")
	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: factories, Steps: []tfresource.TestStep{
		{Config: config("first", "", ""), PlanOnly: true, ExpectError: regexp.MustCompile("Invalid Cursor Origin Repository")},
		{Config: noRepo},
		{Config: noRepo, PlanOnly: true, PreConfig: func() {
			// This is the state an older provider left behind for an Origin link.
			mu.Lock()
			defer mu.Unlock()
			linkedRepo, productionBranch = existing, "main"
		}},
		{Config: unmanaged, Check: tfresource.TestCheckNoResourceAttr(address, "git_repository")},
		{Config: managed, Check: checkLink(existing, "main")},
		{Config: managed, PlanOnly: true},
		{Config: managed, ResourceName: address, ImportState: true, ImportStateVerify: true, ImportStateId: "team_123/prj_123"},
		{Config: second, Check: checkLink("example-workspace/second", "trunk")},
		{Config: unmanaged, Check: tfresource.TestCheckNoResourceAttr(address, "git_repository")},
		{Config: noRepo, Destroy: true},
		{Config: config(existing, "release", ""), Check: checkLink(existing, "release")},
	}})
	mu.Lock()
	defer mu.Unlock()
	if links != 2 || unlinks != 2 || branchUpdates != 1 {
		t.Fatalf("link, unlink, and production branch requests = %d, %d, %d; want 2, 2, 1", links, unlinks, branchUpdates)
	}
}
