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

func authModeConfig(mode string) string {
	return blobConnectionTestConfig(fmt.Sprintf("auth_mode = %q", mode))
}

func checkBlobConnectionAuthMode(prefix, mode string) tfresource.TestCheckFunc {
	name := func(attribute, suffix string, present bool) tfresource.TestCheckFunc {
		if !present {
			return tfresource.TestCheckNoResourceAttr(blobConnectionTestAddress, attribute)
		}
		return tfresource.TestCheckResourceAttr(blobConnectionTestAddress, attribute, prefix+suffix)
	}
	oidc := mode == "oidc" || mode == "both"
	readWriteToken := mode == "read_write_token" || mode == "both"
	return tfresource.ComposeAggregateTestCheckFunc(
		tfresource.TestCheckResourceAttr(blobConnectionTestAddress, "auth_mode", mode),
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

func TestBlobProjectConnectionAuthModeCreate(t *testing.T) {
	for _, tt := range []struct {
		name      string
		config    string
		wantWrite string
		wantMode  string
	}{
		{name: "omitted", config: blobConnectionTestConfig(""), wantWrite: "create oidc=false skip=unset", wantMode: "read_write_token"},
		{name: "read_write_token", config: authModeConfig("read_write_token"), wantWrite: "create oidc=false skip=false", wantMode: "read_write_token"},
		{name: "oidc", config: authModeConfig("oidc"), wantWrite: "create oidc=true skip=true", wantMode: "oidc"},
		{name: "both", config: authModeConfig("both"), wantWrite: "create oidc=true skip=false", wantMode: "both"},
	} {
		for _, storeForbidden := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/storeForbidden=%t", tt.name, storeForbidden), func(t *testing.T) {
				api, url := newBlobConnectionTestAPI(t)
				api.storeForbidden = storeForbidden
				tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
					{
						Config: tt.config,
						Check: tfresource.ComposeAggregateTestCheckFunc(
							api.checkWrites(tt.wantWrite),
							checkBlobConnectionAuthMode("BLOB", tt.wantMode),
						),
					},
					{
						PreConfig:        api.set(func() { api.storeForbidden = false }),
						Config:           tt.config,
						ConfigPlanChecks: expectBlobConnectionAction(plancheck.ResourceActionNoop),
						Check:            checkBlobConnectionAuthMode("BLOB", tt.wantMode),
					},
				}})
			})
		}
	}
}

func TestBlobProjectConnectionAuthModeTransitions(t *testing.T) {
	const update, replace = plancheck.ResourceActionUpdate, plancheck.ResourceActionReplace

	for _, tt := range []struct {
		from, to   string
		wantAction plancheck.ResourceActionType
		wantWrites []string
	}{
		{from: "read_write_token", to: "both", wantAction: update, wantWrites: []string{"upgrade", "update skip=false"}},
		{from: "read_write_token", to: "oidc", wantAction: update, wantWrites: []string{"upgrade", "update skip=true"}},
		{from: "both", to: "oidc", wantAction: update, wantWrites: []string{"update skip=true"}},
		{from: "oidc", to: "both", wantAction: update, wantWrites: []string{"update skip=false"}},
		{from: "both", to: "read_write_token", wantAction: replace, wantWrites: []string{"delete", "create oidc=false skip=false"}},
		{from: "oidc", to: "read_write_token", wantAction: replace, wantWrites: []string{"delete", "create oidc=false skip=false"}},
	} {
		for _, storeForbidden := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s to %s/storeForbidden=%t", tt.from, tt.to, storeForbidden), func(t *testing.T) {
				api, url := newBlobConnectionTestAPI(t)
				api.storeForbidden = storeForbidden
				tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
					{
						Config: authModeConfig(tt.from),
						Check:  func(_ *terraform.State) error { api.takeWrites(); return nil },
					},
					{
						Config:           authModeConfig(tt.to),
						ConfigPlanChecks: expectBlobConnectionAction(tt.wantAction),
						Check: tfresource.ComposeAggregateTestCheckFunc(
							api.checkWrites(tt.wantWrites...),
							checkBlobConnectionAuthMode("BLOB", tt.to),
						),
					},
					{
						PreConfig:        api.set(func() { api.storeForbidden = false }),
						Config:           authModeConfig(tt.to),
						ConfigPlanChecks: expectBlobConnectionAction(plancheck.ResourceActionNoop),
						Check:            checkBlobConnectionAuthMode("BLOB", tt.to),
					},
				}})
			})
		}
	}
}

func TestBlobProjectConnectionAuthModeOmittedKeepsCredentials(t *testing.T) {
	for _, mode := range []string{"read_write_token", "oidc", "both"} {
		for _, storeForbidden := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/storeForbidden=%t", mode, storeForbidden), func(t *testing.T) {
				api, url := newBlobConnectionTestAPI(t)
				api.storeForbidden = storeForbidden
				tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
					{
						Config: authModeConfig(mode),
						Check:  func(_ *terraform.State) error { api.takeWrites(); return nil },
					},
					{
						Config:           blobConnectionTestConfig(""),
						ConfigPlanChecks: expectBlobConnectionAction(plancheck.ResourceActionNoop),
					},
					{
						Config: blobConnectionTestConfig(`env_var_prefix = "ASSETS"`),
						Check: tfresource.ComposeAggregateTestCheckFunc(
							api.checkWrites("update skip=unset"),
							checkBlobConnectionAuthMode("ASSETS", mode),
						),
					},
				}})
			})
		}
	}
}

// Credentials that can't be read must stay unknown. Assuming the default would
// add the read-write token to an OIDC-only project on the next update.
func TestBlobProjectConnectionAuthModeUnknownNeverAddsToken(t *testing.T) {
	api, url := newBlobConnectionTestAPI(t)
	api.connected, api.connectionID, api.prefix = true, 1, "BLOB"
	api.environments = []string{"preview", "production"}
	api.oidc, api.storeForbidden = true, true

	update := func(prefix string) tfresource.TestStep {
		return tfresource.TestStep{
			Config: blobConnectionTestConfig(fmt.Sprintf("env_var_prefix = %q", prefix)),
			Check: tfresource.ComposeAggregateTestCheckFunc(
				api.checkWrites("update skip=unset"),
				tfresource.TestCheckNoResourceAttr(blobConnectionTestAddress, "auth_mode"),
				tfresource.TestCheckNoResourceAttr(blobConnectionTestAddress, "read_write_token_env_var_name"),
			),
		}
	}
	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
		{
			Config: blobConnectionTestConfig(""), ResourceName: blobConnectionTestAddress,
			ImportState: true, ImportStatePersist: true, ImportStateId: "team_test/store_test/spc_1",
		},
		update("FIRST"),
		update("SECOND"),
		{
			PreConfig: api.set(func() { api.storeForbidden = false }),
			Config:    blobConnectionTestConfig(`env_var_prefix = "SECOND"`),
			Check:     checkBlobConnectionAuthMode("SECOND", "oidc"),
		},
	}})
}

func TestBlobProjectConnectionAuthModeUnknownToReadWriteTokenReplaces(t *testing.T) {
	api, url := newBlobConnectionTestAPI(t)
	api.connected, api.connectionID, api.prefix = true, 1, "BLOB"
	api.environments = []string{"preview", "production"}
	api.oidc, api.storeForbidden = true, true

	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
		{
			Config: blobConnectionTestConfig(""), ResourceName: blobConnectionTestAddress,
			ImportState: true, ImportStatePersist: true, ImportStateId: "team_test/store_test/spc_1",
		},
		{
			Config:           authModeConfig("read_write_token"),
			ConfigPlanChecks: expectBlobConnectionAction(plancheck.ResourceActionReplace),
			Check: tfresource.ComposeAggregateTestCheckFunc(
				api.checkWrites("delete", "create oidc=false skip=false"),
				checkBlobConnectionAuthMode("BLOB", "read_write_token"),
			),
		},
		{
			PreConfig:        api.set(func() { api.storeForbidden = false }),
			Config:           authModeConfig("read_write_token"),
			ConfigPlanChecks: expectBlobConnectionAction(plancheck.ResourceActionNoop),
			Check:            checkBlobConnectionAuthMode("BLOB", "read_write_token"),
		},
	}})
}

func TestBlobProjectConnectionAuthModeImportAndDrift(t *testing.T) {
	api, url := newBlobConnectionTestAPI(t)
	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
		{
			Config: authModeConfig("oidc"),
			Check:  func(_ *terraform.State) error { api.takeWrites(); return nil },
		},
		{
			Config: authModeConfig("oidc"), ResourceName: blobConnectionTestAddress,
			ImportState: true, ImportStateVerify: true, ImportStateId: "team_test/store_test/spc_1",
		},
		{
			PreConfig:        api.set(func() { api.readWriteToken = true }),
			Config:           authModeConfig("oidc"),
			ConfigPlanChecks: expectBlobConnectionAction(plancheck.ResourceActionUpdate),
			Check: tfresource.ComposeAggregateTestCheckFunc(
				api.checkWrites("update skip=true"),
				checkBlobConnectionAuthMode("BLOB", "oidc"),
			),
		},
	}})
}

func TestBlobProjectConnectionAuthModeRejectsOtherValues(t *testing.T) {
	_, url := newBlobConnectionTestAPI(t)
	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
		{Config: authModeConfig("none"), ExpectError: regexp.MustCompile("auth_mode value must be one of")},
	}})
}

func TestBlobProjectConnectionReportsRevokedToken(t *testing.T) {
	wantError := regexp.MustCompile("Blob read-write token not added")

	t.Run("create omitted", func(t *testing.T) {
		api, url := newBlobConnectionTestAPI(t)
		api.tokenRevoked = true
		tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
			{Config: blobConnectionTestConfig(""), ExpectError: wantError},
		}})
	})

	t.Run("create", func(t *testing.T) {
		api, url := newBlobConnectionTestAPI(t)
		api.tokenRevoked = true
		tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
			{Config: authModeConfig("both"), ExpectError: wantError},
		}})
	})

	t.Run("oidc to both", func(t *testing.T) {
		api, url := newBlobConnectionTestAPI(t)
		tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
			{Config: authModeConfig("oidc")},
			{
				PreConfig:   api.set(func() { api.tokenRevoked = true }),
				Config:      authModeConfig("both"),
				ExpectError: wantError,
			},
			{
				Config:           authModeConfig("oidc"),
				ConfigPlanChecks: expectBlobConnectionAction(plancheck.ResourceActionNoop),
				Check:            checkBlobConnectionAuthMode("BLOB", "oidc"),
			},
		}})
	})
}

func TestBlobProjectConnectionsDataSourceReadWriteTokenName(t *testing.T) {
	const dataSource, attribute = "data.vercel_blob_project_connections.test", "connections.0.read_write_token_env_var_name"
	dataSourceConfig := func(mode string) string {
		return authModeConfig(mode) + `
data "vercel_blob_project_connections" "test" {
  store_id   = "store_test"
  depends_on = [vercel_blob_project_connection.test]
}
`
	}

	t.Run("oidc", func(t *testing.T) {
		api, url := newBlobConnectionTestAPI(t)
		config := dataSourceConfig("oidc")
		tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
			{Config: config, Check: tfresource.TestCheckNoResourceAttr(dataSource, attribute)},
			{
				PreConfig: api.set(func() { api.storeForbidden = true }),
				Config:    config,
				Check:     tfresource.TestCheckNoResourceAttr(dataSource, attribute),
			},
		}})
	})

	t.Run("read_write_token", func(t *testing.T) {
		api, url := newBlobConnectionTestAPI(t)
		config := dataSourceConfig("read_write_token")
		tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: marketplaceTestProvider(url), Steps: []tfresource.TestStep{
			{Config: config, Check: tfresource.TestCheckResourceAttr(dataSource, attribute, "BLOB_READ_WRITE_TOKEN")},
			{
				PreConfig: api.set(func() { api.storeForbidden = true }),
				Config:    config,
				Check:     tfresource.TestCheckNoResourceAttr(dataSource, attribute),
			},
		}})
	})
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
