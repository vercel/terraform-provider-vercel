package vercel

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

const blobConnectionTestAddress = "vercel_blob_project_connection.test"

type blobConnectionTestAPI struct {
	t  *testing.T
	mu sync.Mutex

	connected      bool
	connectionID   int
	prefix         string
	environments   []string
	oidc           bool
	readWriteToken bool

	tokenRevoked   bool
	storeForbidden bool
	writes         []string
}

func newBlobConnectionTestAPI(t *testing.T) (*blobConnectionTestAPI, string) {
	t.Helper()
	api := &blobConnectionTestAPI{t: t}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	return api, server.URL
}

func (a *blobConnectionTestAPI) set(change func()) func() {
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		change()
	}
}

func (a *blobConnectionTestAPI) takeWrites() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	writes := a.writes
	a.writes = nil
	return writes
}

func (a *blobConnectionTestAPI) id() string {
	return fmt.Sprintf("spc_%d", a.connectionID)
}

func (a *blobConnectionTestAPI) environmentVariables() []string {
	names := []string{}
	if a.readWriteToken {
		names = append(names, a.prefix+"_READ_WRITE_TOKEN")
	}
	if a.oidc {
		names = append(names, a.prefix+"_STORE_ID", a.prefix+"_WEBHOOK_PUBLIC_KEY")
	}
	return names
}

func (a *blobConnectionTestAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if r.URL.Query().Get("teamId") != "team_test" {
		a.t.Errorf("missing team scope: %s", r.URL)
	}

	oidcHeader := r.Header.Get("x-vercel-use-oidc") == "1"
	var body struct {
		EnvVarEnvironments []string `json:"envVarEnvironments"`
		EnvVarPrefix       string   `json:"envVarPrefix"`
		SkipReadWriteToken *bool    `json:"skipReadWriteToken"`
	}
	if r.Method == http.MethodPatch || (r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/connections")) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			a.t.Error(err)
		}
	}
	skip := "unset"
	if body.SkipReadWriteToken != nil {
		skip = fmt.Sprint(*body.SkipReadWriteToken)
	}

	const connections = "/v1/storage/stores/store_test/connections"
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/storage/stores/store_test":
		if a.storeForbidden {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"error":{"code":"forbidden","message":"Not authorized"}}`)
			return
		}
		projects := []map[string]any{}
		if a.connected {
			projects = append(projects, map[string]any{"id": a.id(), "environmentVariables": a.environmentVariables()})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"store": map[string]any{"id": "store_test", "projectsMetadata": projects}})
	case "GET " + connections:
		items := []map[string]any{}
		if a.connected {
			items = append(items, map[string]any{
				"id": a.id(), "projectId": "prj_test", "envVarPrefix": a.prefix, "envVarEnvironments": a.environments,
				"project": map[string]any{"id": "prj_test", "name": "test"},
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"connections": items})
	case "POST " + connections:
		a.writes = append(a.writes, fmt.Sprintf("create oidc=%t skip=%s", oidcHeader, skip))
		a.connected = true
		a.connectionID++
		a.prefix = body.EnvVarPrefix
		a.environments = body.EnvVarEnvironments
		a.oidc = oidcHeader
		a.readWriteToken = !a.tokenRevoked && skip != "true"
		w.WriteHeader(http.StatusCreated)
	case "POST " + connections + "/" + a.id() + "/upgrade-to-oidc":
		a.writes = append(a.writes, "upgrade")
		if !oidcHeader {
			a.t.Error("upgrade request is missing the OIDC header")
		}
		a.oidc = true
		fmt.Fprint(w, `{}`)
	case "PATCH " + connections + "/" + a.id():
		a.writes = append(a.writes, "update skip="+skip)
		a.prefix = body.EnvVarPrefix
		a.environments = body.EnvVarEnvironments
		if body.SkipReadWriteToken != nil {
			a.readWriteToken = !*body.SkipReadWriteToken
		}
		if a.tokenRevoked {
			a.readWriteToken = false
		}
		fmt.Fprint(w, `{}`)
	case "DELETE " + connections + "/" + a.id():
		a.writes = append(a.writes, "delete")
		a.connected = false
		w.WriteHeader(http.StatusNoContent)
	default:
		a.t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		http.NotFound(w, r)
	}
}

func (a *blobConnectionTestAPI) checkWrites(want ...string) tfresource.TestCheckFunc {
	return func(_ *terraform.State) error {
		if got := a.takeWrites(); !slices.Equal(got, want) {
			return fmt.Errorf("writes = %q, want %q", got, want)
		}
		return nil
	}
}

func blobConnectionTestConfig(attributes string) string {
	return fmt.Sprintf(`
resource "vercel_blob_project_connection" "test" {
  blob_store_id = "store_test"
  project_id    = "prj_test"
  %s
}
`, attributes)
}

func checkBlobConnectionCredentials(prefix string, oidc, readWriteToken bool) tfresource.TestCheckFunc {
	name := func(attribute, suffix string, present bool) tfresource.TestCheckFunc {
		if !present {
			return tfresource.TestCheckNoResourceAttr(blobConnectionTestAddress, attribute)
		}
		return tfresource.TestCheckResourceAttr(blobConnectionTestAddress, attribute, prefix+suffix)
	}
	return tfresource.ComposeAggregateTestCheckFunc(
		tfresource.TestCheckResourceAttr(blobConnectionTestAddress, "oidc_enabled", fmt.Sprint(oidc)),
		tfresource.TestCheckResourceAttr(blobConnectionTestAddress, "read_write_token_enabled", fmt.Sprint(readWriteToken)),
		name("read_write_token_env_var_name", "_READ_WRITE_TOKEN", readWriteToken),
		name("store_id_env_var_name", "_STORE_ID", oidc),
		name("webhook_public_key_env_var_name", "_WEBHOOK_PUBLIC_KEY", oidc),
	)
}

func expectBlobConnectionAction(action plancheck.ResourceActionType) tfresource.ConfigPlanChecks {
	return tfresource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(blobConnectionTestAddress, action),
	}}
}

func TestBlobProjectConnectionMigratesToOIDC(t *testing.T) {
	api, url := newBlobConnectionTestAPI(t)
	oidcOnly := blobConnectionTestConfig("oidc_enabled = true\nread_write_token_enabled = false")

	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
		{
			Config: blobConnectionTestConfig(""),
			Check: tfresource.ComposeAggregateTestCheckFunc(
				api.checkWrites("create oidc=false skip=unset"),
				checkBlobConnectionCredentials("BLOB", false, true),
			),
		},
		{
			Config:           blobConnectionTestConfig("oidc_enabled = true"),
			ConfigPlanChecks: expectBlobConnectionAction(plancheck.ResourceActionUpdate),
			Check: tfresource.ComposeAggregateTestCheckFunc(
				api.checkWrites("upgrade", "update skip=false"),
				checkBlobConnectionCredentials("BLOB", true, true),
			),
		},
		{
			Config:           oidcOnly,
			ConfigPlanChecks: expectBlobConnectionAction(plancheck.ResourceActionUpdate),
			Check: tfresource.ComposeAggregateTestCheckFunc(
				api.checkWrites("update skip=true"),
				checkBlobConnectionCredentials("BLOB", true, false),
			),
		},
		{
			Config: oidcOnly, ResourceName: blobConnectionTestAddress,
			ImportState: true, ImportStateVerify: true, ImportStateId: "team_test/store_test/spc_1",
		},
		{
			// Omitting the attributes keeps the credentials, including across other updates.
			Config:           blobConnectionTestConfig(`env_var_prefix = "ASSETS"`),
			ConfigPlanChecks: expectBlobConnectionAction(plancheck.ResourceActionUpdate),
			Check: tfresource.ComposeAggregateTestCheckFunc(
				api.checkWrites("update skip=true"),
				checkBlobConnectionCredentials("ASSETS", true, false),
			),
		},
		{
			PreConfig:        api.set(func() { api.readWriteToken = true }),
			Config:           oidcOnly,
			ConfigPlanChecks: expectBlobConnectionAction(plancheck.ResourceActionUpdate),
			Check: tfresource.ComposeAggregateTestCheckFunc(
				api.checkWrites("update skip=true"),
				checkBlobConnectionCredentials("BLOB", true, false),
			),
		},
		{
			Config:           blobConnectionTestConfig("oidc_enabled = false"),
			ConfigPlanChecks: expectBlobConnectionAction(plancheck.ResourceActionReplace),
			Check: tfresource.ComposeAggregateTestCheckFunc(
				api.checkWrites("delete", "create oidc=false skip=unset"),
				checkBlobConnectionCredentials("BLOB", false, true),
			),
		},
	}})
}

func TestBlobProjectConnectionCreatesWithOIDC(t *testing.T) {
	for _, tt := range []struct {
		name           string
		attributes     string
		wantWrite      string
		readWriteToken bool
	}{
		{name: "OIDC only", attributes: "oidc_enabled = true\nread_write_token_enabled = false", wantWrite: "create oidc=true skip=true"},
		{name: "OIDC and default token", attributes: "oidc_enabled = true", wantWrite: "create oidc=true skip=unset", readWriteToken: true},
		{name: "OIDC and explicit token", attributes: "oidc_enabled = true\nread_write_token_enabled = true", wantWrite: "create oidc=true skip=false", readWriteToken: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			api, url := newBlobConnectionTestAPI(t)
			tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{{
				Config: blobConnectionTestConfig(tt.attributes),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					api.checkWrites(tt.wantWrite),
					checkBlobConnectionCredentials("BLOB", true, tt.readWriteToken),
				),
			}}})
		})
	}
}

func TestBlobProjectConnectionRequiresCredentials(t *testing.T) {
	_, url := newBlobConnectionTestAPI(t)
	wantError := regexp.MustCompile("connection has no credentials")
	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
		{Config: blobConnectionTestConfig("read_write_token_enabled = false"), ExpectError: wantError},
		{Config: blobConnectionTestConfig("oidc_enabled = false\nread_write_token_enabled = false"), ExpectError: wantError},
	}})
}

func TestBlobProjectConnectionReportsRevokedToken(t *testing.T) {
	api, url := newBlobConnectionTestAPI(t)
	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
		{Config: blobConnectionTestConfig("oidc_enabled = true")},
		{
			PreConfig:   api.set(func() { api.tokenRevoked, api.readWriteToken = true, false }),
			Config:      blobConnectionTestConfig("oidc_enabled = true\nread_write_token_enabled = true"),
			ExpectError: regexp.MustCompile("Blob read-write token not added"),
		},
		{
			Config: blobConnectionTestConfig("oidc_enabled = true"),
			Check:  checkBlobConnectionCredentials("BLOB", true, false),
		},
	}})
}

func TestBlobProjectConnectionReadableWithoutStoreAccess(t *testing.T) {
	api, url := newBlobConnectionTestAPI(t)
	config := blobConnectionTestConfig("oidc_enabled = true\nread_write_token_enabled = false")
	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
		{Config: config},
		{
			PreConfig: api.set(func() { api.storeForbidden = true }),
			Config: config + `
data "vercel_blob_project_connections" "test" {
  store_id = "store_test"
}
`,
			ConfigPlanChecks: expectBlobConnectionAction(plancheck.ResourceActionNoop),
			Check: tfresource.ComposeAggregateTestCheckFunc(
				checkBlobConnectionCredentials("BLOB", true, false),
				tfresource.TestCheckResourceAttr("data.vercel_blob_project_connections.test", "connections.0.read_write_token_env_var_name", "BLOB_READ_WRITE_TOKEN"),
			),
		},
		{
			PreConfig: api.set(func() { api.storeForbidden = false }),
			Config: config + `
data "vercel_blob_project_connections" "test" {
  store_id = "store_test"
}
`,
			Check: tfresource.TestCheckNoResourceAttr("data.vercel_blob_project_connections.test", "connections.0.read_write_token_env_var_name"),
		},
	}})
}

func TestBlobProjectConnectionAppliesWithoutStoreAccess(t *testing.T) {
	const (
		oidcOnly      = "oidc_enabled = true\nread_write_token_enabled = false"
		tokenExplicit = "read_write_token_enabled = true"
		assetsPrefix  = "\nenv_var_prefix = \"ASSETS\""
	)

	for _, tt := range []struct {
		name                              string
		create, update                    string
		createdOIDC, createdToken         bool
		updatedOIDC, updatedToken         bool
		wantCreateWrites, wantUpdateWrite []string
	}{
		{
			name:   "defaults",
			create: "", createdToken: true,
			update: assetsPrefix, updatedToken: true,
			wantCreateWrites: []string{"create oidc=false skip=unset"},
			wantUpdateWrite:  []string{"update skip=false"},
		},
		{
			name:   "explicit token",
			create: tokenExplicit, createdToken: true,
			update: tokenExplicit + assetsPrefix, updatedToken: true,
			wantCreateWrites: []string{"create oidc=false skip=false"},
			wantUpdateWrite:  []string{"update skip=false"},
		},
		{
			name:   "OIDC only",
			create: oidcOnly, createdOIDC: true,
			update: oidcOnly + assetsPrefix, updatedOIDC: true,
			wantCreateWrites: []string{"create oidc=true skip=true"},
			wantUpdateWrite:  []string{"update skip=true"},
		},
		{
			name:   "omitted attributes keep prior credentials",
			create: oidcOnly, createdOIDC: true,
			update: assetsPrefix, updatedOIDC: true,
			wantCreateWrites: []string{"create oidc=true skip=true"},
			wantUpdateWrite:  []string{"update skip=true"},
		},
		{
			name:   "defaults to OIDC only",
			create: "", createdToken: true,
			update: oidcOnly + assetsPrefix, updatedOIDC: true,
			wantCreateWrites: []string{"create oidc=false skip=unset"},
			wantUpdateWrite:  []string{"upgrade", "update skip=true"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			api, url := newBlobConnectionTestAPI(t)
			api.storeForbidden = true
			tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
				{
					Config: blobConnectionTestConfig(tt.create),
					Check: tfresource.ComposeAggregateTestCheckFunc(
						api.checkWrites(tt.wantCreateWrites...),
						checkBlobConnectionCredentials("BLOB", tt.createdOIDC, tt.createdToken),
					),
				},
				{
					Config:           blobConnectionTestConfig(tt.update),
					ConfigPlanChecks: expectBlobConnectionAction(plancheck.ResourceActionUpdate),
					Check: tfresource.ComposeAggregateTestCheckFunc(
						api.checkWrites(tt.wantUpdateWrite...),
						checkBlobConnectionCredentials("ASSETS", tt.updatedOIDC, tt.updatedToken),
					),
				},
				{
					// The values saved without store access match what the API reports.
					PreConfig:        api.set(func() { api.storeForbidden = false }),
					Config:           blobConnectionTestConfig(tt.update),
					ConfigPlanChecks: expectBlobConnectionAction(plancheck.ResourceActionNoop),
					Check:            checkBlobConnectionCredentials("ASSETS", tt.updatedOIDC, tt.updatedToken),
				},
			}})
		})
	}
}

func TestBlobConnectionEnvVarName(t *testing.T) {
	for _, tt := range []struct {
		name      string
		variables []string
		want      types.String
	}{
		{name: "prefixed", variables: []string{"BLOB_READ_WRITE_TOKEN", "BLOB_STORE_ID"}, want: types.StringValue("BLOB_STORE_ID")},
		{name: "default prefix omitted by the API", variables: []string{"STORE_ID"}, want: types.StringValue("BLOB_STORE_ID")},
		{name: "absent", variables: []string{"BLOB_READ_WRITE_TOKEN"}, want: types.StringNull()},
		{name: "unreadable", want: types.StringNull()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := blobConnectionEnvVarName(client.BlobProjectConnection{EnvironmentVariables: tt.variables}, "BLOB", blobStoreIDEnvVarSuffix)
			if !got.Equal(tt.want) {
				t.Errorf("name = %s, want %s", got, tt.want)
			}
		})
	}
}
