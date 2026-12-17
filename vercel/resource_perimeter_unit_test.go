package vercel

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

// perimeterTestAPI is an in-memory Perimeters API with the version checks of
// the real one.
type perimeterTestAPI struct {
	t            *testing.T
	mu           sync.Mutex
	perimeters   map[string]*client.Perimeter
	formerName   map[string]string
	nextID       int
	puts         int
	descriptions []string
	// createDisabled mirrors a team without Egress Firewall access, which can
	// manage existing Perimeters but not create new ones.
	createDisabled bool
}

func newPerimeterTestAPI(t *testing.T) (*perimeterTestAPI, *client.Client) {
	t.Helper()
	a := &perimeterTestAPI{t: t, perimeters: map[string]*client.Perimeter{}, formerName: map[string]string{}}
	server := httptest.NewServer(http.HandlerFunc(a.serve))
	t.Cleanup(server.Close)
	return a, client.New("test").WithBaseURL(server.URL).WithTeam(client.Team{ID: "team_123"})
}

func perimeterTestError(w http.ResponseWriter, status int, code, message string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": code, "message": message}})
}

func (a *perimeterTestAPI) find(idOrName string) *client.Perimeter {
	if p, ok := a.perimeters[idOrName]; ok {
		return p
	}
	for _, p := range a.perimeters {
		if p.Metadata.Name == idOrName {
			return p
		}
	}
	if id, ok := a.formerName[idOrName]; ok {
		return a.perimeters[id]
	}
	return nil
}

func (a *perimeterTestAPI) serve(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if got := r.URL.Query().Get("teamId"); got != "team_123" {
		a.t.Errorf("teamId = %q, want team_123", got)
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1/perimeters"), "/"), "/")
	var body struct {
		Metadata            client.CreatePerimeterMetadata       `json:"metadata"`
		Policy              *client.PerimeterPolicy              `json:"policy"`
		AuthorizedWorkloads []client.PerimeterAuthorizedWorkload `json:"authorizedWorkloads"`
		DefaultRoute        client.PerimeterTrafficRoute         `json:"defaultRoute"`
		Routes              []client.PerimeterRouteRule          `json:"routes"`
		Name                string                               `json:"name"`
		Description         string                               `json:"description"`
	}
	if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodDelete {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			perimeterTestError(w, 400, "bad_request", err.Error())
			return
		}
	}
	if len(body.Routes) > 1 {
		perimeterTestError(w, 400, "bad_request", "routes contains more than one rule")
		return
	}
	for _, wl := range body.AuthorizedWorkloads {
		if wl.OwnerID != "team_123" {
			perimeterTestError(w, 400, "bad_request", "authorizedWorkloads contains an invalid workload")
			return
		}
	}

	if r.Method == http.MethodPost && parts[0] == "" {
		if a.createDisabled {
			perimeterTestError(w, 404, "not_found", "Not Found")
			return
		}
		for _, wl := range body.AuthorizedWorkloads {
			if wl.Enforced {
				perimeterTestError(w, 400, "bad_request", "enforced cannot be set when creating a perimeter")
				return
			}
		}
		a.nextID++
		id := fmt.Sprintf("pmtr_%028d", a.nextID)
		p := &client.Perimeter{
			Metadata:            client.PerimeterMetadata{ID: id, Name: body.Metadata.Name, OwnerID: "team_123", Version: 1},
			Policy:              body.Policy,
			AuthorizedWorkloads: body.AuthorizedWorkloads,
			DefaultRoute:        body.DefaultRoute,
			Routes:              body.Routes,
		}
		a.perimeters[id] = p
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(p)
		return
	}

	p := a.find(parts[0])
	if p == nil {
		perimeterTestError(w, 404, "not_found", "Not Found")
		return
	}
	if r.Method == http.MethodGet {
		_ = json.NewEncoder(w).Encode(p)
		return
	}
	if parts[0] != p.Metadata.ID {
		perimeterTestError(w, 400, "bad_request", "mutations require a perimeter ID")
		return
	}
	previous, _ := strconv.ParseInt(r.URL.Query().Get("previousVersion"), 10, 64)
	if previous != p.Metadata.Version {
		perimeterTestError(w, 409, "conflict", "The perimeter has changed since it was read.")
		return
	}

	if r.Method != http.MethodDelete {
		a.descriptions = append(a.descriptions, body.Description)
	}
	switch {
	case r.Method == http.MethodPut:
		for _, wl := range body.AuthorizedWorkloads {
			if wl.Enforced && !wl.AllProjects {
				perimeterTestError(w, 400, "bad_request", "enforced requires allProjects")
				return
			}
			if holder := a.enforcer(wl.WorkloadType); wl.Enforced && holder != nil && holder != p {
				perimeterTestError(w, 409, "perimeter_enforcement_conflict", fmt.Sprintf("%s is already enforced for %s in this team.", holder.Metadata.Name, wl.WorkloadType))
				return
			}
		}
		a.puts++
		p.Policy = body.Policy
		p.AuthorizedWorkloads = body.AuthorizedWorkloads
		p.DefaultRoute = body.DefaultRoute
		p.Routes = body.Routes
	case r.Method == http.MethodPost && len(parts) == 2 && parts[1] == "rename":
		a.formerName[p.Metadata.Name] = p.Metadata.ID
		p.Metadata.Name = body.Name
	case r.Method == http.MethodDelete:
		if len(p.AuthorizedWorkloads) > 0 {
			perimeterTestError(w, 409, "perimeter_workloads_still_authorized", "The perimeter still has authorized workloads.")
			return
		}
		delete(a.perimeters, p.Metadata.ID)
		w.WriteHeader(204)
		return
	default:
		a.t.Errorf("unexpected request %s %s", r.Method, r.URL)
		perimeterTestError(w, 404, "not_found", "Not Found")
		return
	}
	p.Metadata.Version++
	_ = json.NewEncoder(w).Encode(p)
}

func (a *perimeterTestAPI) enforcer(workloadType string) *client.Perimeter {
	for _, p := range a.perimeters {
		for _, wl := range p.AuthorizedWorkloads {
			if wl.Enforced && wl.WorkloadType == workloadType {
				return p
			}
		}
	}
	return nil
}

// setEnforced changes enforcement outside Terraform.
func (a *perimeterTestAPI) setEnforced(name string, enforced bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.find(name)
	for i := range p.AuthorizedWorkloads {
		if p.AuthorizedWorkloads[i].AllProjects {
			p.AuthorizedWorkloads[i].Enforced = enforced
		}
	}
	p.Metadata.Version++
}

func (a *perimeterTestAPI) enforcedTypes(t *testing.T, name string) string {
	t.Helper()
	var types []string
	for _, wl := range a.get(t, name).AuthorizedWorkloads {
		if wl.Enforced {
			types = append(types, wl.WorkloadType)
		}
	}
	sort.Strings(types)
	return strings.Join(types, ",")
}

func (a *perimeterTestAPI) get(t *testing.T, name string) client.Perimeter {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.find(name)
	if p == nil {
		t.Fatalf("perimeter %s not found", name)
	}
	return *p
}

func (a *perimeterTestAPI) checkDestroy(_ *terraform.State) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.perimeters) != 0 {
		return fmt.Errorf("%d perimeters left behind", len(a.perimeters))
	}
	return nil
}

const perimeterTestFull = `
resource "vercel_perimeter" "test" {
  name = "payments-prod"

  policy {
    allowed_domains = ["api.stripe.com", "*.stripe.com"]
    denied_cidrs    = ["198.51.100.0/24"]
  }

  authorized_workload {
    project_id     = "prj_123"
    workload_types = ["function", "sandbox"]
  }

  authorized_workload {
    all_projects   = true
    workload_types = ["sandbox"]
  }

  default_route {
    type = "secure_compute"
    secure_compute_network {
      network_id = "sn_iad"
      region     = "iad1"
    }
  }

  route {
    domains = ["*.partner.example"]
    type    = "direct_internet"
  }
}
`

const perimeterTestUpdated = `
resource "vercel_perimeter" "test" {
  name           = "payments-renamed"
  change_message = "rename and narrow"

  policy {
    allowed_cidrs = ["203.0.113.0/24"]
    denied_cidrs  = ["198.51.100.0/24"]
  }

  authorized_workload {
    project_id     = "prj_123"
    workload_types = ["function"]
  }
}
`

const perimeterTestNoWorkloads = `
resource "vercel_perimeter" "test" {
  name = "payments-renamed"

  policy {
    allowed_cidrs = ["203.0.113.0/24"]
    denied_cidrs  = ["198.51.100.0/24"]
  }
}
`

func TestPerimeterLifecycle(t *testing.T) {
	a, c := newPerimeterTestAPI(t)
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: projectStaticIPsTestFactories(c),
		CheckDestroy:             a.checkDestroy,
		Steps: []tfresource.TestStep{
			{
				Config: perimeterTestFull,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("vercel_perimeter.test", "id", "pmtr_0000000000000000000000000001"),
					tfresource.TestCheckResourceAttr("vercel_perimeter.test", "team_id", "team_123"),
					tfresource.TestCheckResourceAttr("vercel_perimeter.test", "version", "1"),
					tfresource.TestCheckResourceAttr("vercel_perimeter.test", "authorized_workload.#", "2"),
					tfresource.TestCheckResourceAttr("vercel_perimeter.test", "default_route.type", "secure_compute"),
					tfresource.TestCheckTypeSetElemNestedAttrs("vercel_perimeter.test", "route.*", map[string]string{"type": "direct_internet", "domains.0": "*.partner.example"}),
					func(*terraform.State) error {
						p := a.get(t, "payments-prod")
						if p.Policy == nil || p.Policy.User == nil || len(p.Policy.User.AllowedDomains) != 2 {
							return fmt.Errorf("unexpected policy %#v", p.Policy)
						}
						if len(p.AuthorizedWorkloads) != 3 {
							return fmt.Errorf("expected 3 workload entries, got %#v", p.AuthorizedWorkloads)
						}
						if p.Routes[0].Route == nil || p.Routes[0].Route.DirectInternet == nil {
							return fmt.Errorf("unexpected routes %#v", p.Routes)
						}
						return nil
					},
				),
			},
			{Config: perimeterTestFull, PlanOnly: true},
			{
				Config: perimeterTestUpdated,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("vercel_perimeter.test", "name", "payments-renamed"),
					tfresource.TestCheckResourceAttr("vercel_perimeter.test", "version", "3"),
					tfresource.TestCheckNoResourceAttr("vercel_perimeter.test", "default_route.type"),
					tfresource.TestCheckResourceAttr("vercel_perimeter.test", "route.#", "0"),
					func(*terraform.State) error {
						p := a.get(t, "payments-renamed")
						if p.DefaultRoute.DirectInternet == nil || len(p.Routes) != 0 {
							return fmt.Errorf("routing was not reset: %#v %#v", p.DefaultRoute, p.Routes)
						}
						a.mu.Lock()
						defer a.mu.Unlock()
						want := []string{"rename and narrow", "rename and narrow"}
						if strings.Join(a.descriptions, "|") != strings.Join(want, "|") {
							return fmt.Errorf("descriptions = %q, want %q", a.descriptions, want)
						}
						return nil
					},
				),
			},
			{Config: perimeterTestUpdated, PlanOnly: true},
			{
				ResourceName:            "vercel_perimeter.test",
				ImportState:             true,
				ImportStateId:           "team_123/payments-renamed",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"change_message"},
			},
			{
				Config:      perimeterTestUpdated,
				Destroy:     true,
				ExpectError: regexp.MustCompile(`Perimeter still authorizes workloads`),
			},
			{Config: perimeterTestNoWorkloads},
		},
	})
}

func TestPerimeterAllowAllShapes(t *testing.T) {
	for name, config := range map[string]string{
		"no blocks": `resource "vercel_perimeter" "test" { name = "allow-all" }`,
		"empty policy block": `resource "vercel_perimeter" "test" {
  name = "allow-all"
  policy {}
  default_route { type = "direct_internet" }
}`,
		"empty lists": `resource "vercel_perimeter" "test" {
  name = "allow-all"
  policy {
    block_all       = false
    allowed_domains = []
  }
}`,
	} {
		t.Run(name, func(t *testing.T) {
			a, c := newPerimeterTestAPI(t)
			tfresource.UnitTest(t, tfresource.TestCase{
				ProtoV6ProviderFactories: projectStaticIPsTestFactories(c),
				CheckDestroy:             a.checkDestroy,
				Steps: []tfresource.TestStep{
					{Config: config},
					{Config: config, PlanOnly: true},
				},
			})
			if a.puts != 0 {
				t.Fatalf("expected no PUTs, got %d", a.puts)
			}
		})
	}
}

func TestPerimeterRouteShape(t *testing.T) {
	a, c := newPerimeterTestAPI(t)
	// The network ID is unknown at plan time, so the route cannot be paired
	// with its planned value by content.
	config := func(cidrs string) string {
		return fmt.Sprintf(`
resource "terraform_data" "network" {
  input = "sn_iad"
}

resource "vercel_perimeter" "test" {
  name = "routes"

  route {
    domains = ["*.partner.example"]
    cidrs   = %s
    type    = "secure_compute"
    secure_compute_network {
      network_id = terraform_data.network.output
      region     = "iad1"
    }
  }
}
`, cidrs)
	}
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: projectStaticIPsTestFactories(c),
		CheckDestroy:             a.checkDestroy,
		Steps: []tfresource.TestStep{
			{
				Config: config("[]"),
				Check: tfresource.TestCheckTypeSetElemNestedAttrs("vercel_perimeter.test", "route.*", map[string]string{
					"type":                                "secure_compute",
					"cidrs.#":                             "0",
					"secure_compute_network.0.network_id": "sn_iad",
				}),
			},
			{Config: config("[]"), PlanOnly: true},
			{
				Config: config(`["203.0.113.0/24"]`),
				Check: tfresource.TestCheckTypeSetElemNestedAttrs("vercel_perimeter.test", "route.*", map[string]string{
					"domains.0": "*.partner.example",
					"cidrs.0":   "203.0.113.0/24",
				}),
			},
			{Config: config(`["203.0.113.0/24"]`), PlanOnly: true},
		},
	})
	if a.puts != 1 {
		t.Fatalf("expected 1 PUT, got %d", a.puts)
	}
}

func TestPerimeterAfterAccessRevoked(t *testing.T) {
	a, c := newPerimeterTestAPI(t)
	config := func(name, domain string) string {
		return fmt.Sprintf(`resource "vercel_perimeter" %q {
  name = %q
  policy {
    allowed_domains = [%q]
  }
}
`, name, name, domain)
	}
	revoke := func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.createDisabled = true
	}
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: projectStaticIPsTestFactories(c),
		CheckDestroy:             a.checkDestroy,
		Steps: []tfresource.TestStep{
			{Config: config("existing", "a.example.com")},
			{PreConfig: revoke, Config: config("existing", "a.example.com"), PlanOnly: true},
			{
				Config: config("existing", "b.example.com"),
				Check:  tfresource.TestCheckResourceAttr("vercel_perimeter.existing", "version", "2"),
			},
			{
				Config:      config("existing", "b.example.com") + config("another", "c.example.com"),
				ExpectError: regexp.MustCompile(`does not\s+have access to the Egress Firewall`),
			},
		},
	})
}

func TestPerimeterChangeMessageOnlyDoesNotWrite(t *testing.T) {
	a, c := newPerimeterTestAPI(t)
	config := func(message string) string {
		return fmt.Sprintf(`resource "vercel_perimeter" "test" {
  name           = "messages"
  change_message = %q
}`, message)
	}
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: projectStaticIPsTestFactories(c),
		CheckDestroy:             a.checkDestroy,
		Steps: []tfresource.TestStep{
			{Config: config("one")},
			{Config: config("two"), Check: tfresource.TestCheckResourceAttr("vercel_perimeter.test", "version", "1")},
		},
	})
	if a.puts != 0 {
		t.Fatalf("expected no PUTs, got %d", a.puts)
	}
}

func TestPerimeterValidation(t *testing.T) {
	for name, tc := range map[string]struct {
		config string
		err    string
	}{
		"block all with lists": {
			config: `policy {
    block_all     = true
    denied_cidrs  = ["10.0.0.0/8"]
  }`,
			err: "`block_all` cannot be combined",
		},
		"cidrs with domains": {
			config: `policy {
    allowed_cidrs   = ["10.0.0.0/8"]
    allowed_domains = ["example.com"]
  }`,
			err: "`allowed_cidrs` cannot be combined",
		},
		"both scopes": {
			config: `authorized_workload {
    project_id     = "prj_1"
    all_projects   = true
    workload_types = ["function"]
  }`,
			err: "Exactly one of `project_id` or `all_projects`",
		},
		"all projects false": {
			config: `authorized_workload {
    all_projects   = false
    workload_types = ["function"]
  }`,
			err: "`all_projects` must be `true`",
		},
		"duplicate scope": {
			config: `authorized_workload {
    project_id     = "prj_1"
    workload_types = ["function"]
  }
  authorized_workload {
    project_id     = "prj_1"
    workload_types = ["sandbox"]
  }`,
			err: "Only one `authorized_workload` block",
		},
		"bad workload type": {
			config: `authorized_workload {
    project_id     = "prj_1"
    workload_types = ["lambda"]
  }`,
			err: "value must be one of",
		},
		"secure compute without networks": {
			config: `default_route { type = "secure_compute" }`,
			err:    "At least one `secure_compute_network`",
		},
		"direct internet with networks": {
			config: `default_route {
    type = "direct_internet"
    secure_compute_network {
      network_id = "sn"
      region     = "iad1"
    }
  }`,
			err: "blocks are only allowed",
		},
		"default route without type": {
			config: `default_route {}`,
			err:    "is required when the",
		},
		"two routes": {
			config: `route {
    domains = ["a.example.com"]
    type    = "direct_internet"
  }
  route {
    cidrs = ["203.0.113.0/24"]
    type  = "default"
  }`,
			err: "must contain at most 1",
		},
		"empty route match": {
			config: `route { type = "default" }`,
			err:    "must match at least one domain or CIDR",
		},
		"two secure compute targets": {
			config: `default_route {
    type = "secure_compute"
    secure_compute_network {
      network_id = "sn"
      region     = "iad1"
    }
  }
  route {
    domains = ["example.com"]
    type    = "secure_compute"
    secure_compute_network {
      network_id = "sn2"
      region     = "sfo1"
    }
  }`,
			err: "cannot both target Secure Compute",
		},
		"enforced for one project": {
			config: `authorized_workload {
    project_id     = "prj_1"
    workload_types = ["sandbox"]
    enforced       = true
  }`,
			err: "`enforced` requires `all_projects = true`",
		},
		"enforced with secure compute": {
			config: `authorized_workload {
    all_projects   = true
    workload_types = ["sandbox"]
    enforced       = true
  }
  route {
    domains = ["example.com"]
    type    = "secure_compute"
    secure_compute_network {
      network_id = "sn"
      region     = "iad1"
    }
  }`,
			err: "routes through Secure Compute cannot be enforced",
		},
		"two enforced blocks": {
			config: `authorized_workload {
    all_projects   = true
    workload_types = ["sandbox"]
    enforced       = true
  }
  authorized_workload {
    all_projects   = true
    workload_types = ["function"]
    enforced       = true
  }`,
			err: "may target all projects with `enforced =",
		},
		"type enforced and not": {
			config: `authorized_workload {
    all_projects   = true
    workload_types = ["sandbox"]
    enforced       = true
  }
  authorized_workload {
    all_projects   = true
    workload_types = ["sandbox", "function"]
  }`,
			err: "Workload type `sandbox` is in two `all_projects` blocks",
		},
		"bad name": {
			config: ``,
			err:    "must use lowercase letters",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, c := newPerimeterTestAPI(t)
			perimeterName := "valid"
			if name == "bad name" {
				perimeterName = "Invalid_Name"
			}
			tfresource.UnitTest(t, tfresource.TestCase{
				ProtoV6ProviderFactories: projectStaticIPsTestFactories(c),
				Steps: []tfresource.TestStep{{
					Config:      fmt.Sprintf("resource \"vercel_perimeter\" \"test\" {\n  name = %q\n  %s\n}", perimeterName, tc.config),
					PlanOnly:    true,
					ExpectError: regexp.MustCompile(regexp.QuoteMeta(tc.err)),
				}},
			})
		})
	}
}

func TestPerimeterDataSource(t *testing.T) {
	a, c := newPerimeterTestAPI(t)
	resourceConfig := `
resource "vercel_perimeter" "test" {
  name = "lookup"
  policy {
    block_all = true
  }
  authorized_workload {
    project_id     = "prj_123"
    workload_types = ["function"]
  }
}
`
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: projectStaticIPsTestFactories(c),
		Steps: []tfresource.TestStep{
			{Config: resourceConfig},
			{
				Config: resourceConfig + `
data "vercel_perimeter" "by_name" {
  name = vercel_perimeter.test.name
}
data "vercel_perimeter" "by_id" {
  id = vercel_perimeter.test.id
}
`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttrPair("data.vercel_perimeter.by_name", "id", "vercel_perimeter.test", "id"),
					tfresource.TestCheckResourceAttr("data.vercel_perimeter.by_id", "name", "lookup"),
					tfresource.TestCheckResourceAttr("data.vercel_perimeter.by_id", "team_id", "team_123"),
					tfresource.TestCheckResourceAttr("data.vercel_perimeter.by_id", "version", "1"),
					tfresource.TestCheckResourceAttr("data.vercel_perimeter.by_id", "policy.block_all", "true"),
					tfresource.TestCheckResourceAttr("data.vercel_perimeter.by_id", "policy.allowed_domains.#", "0"),
					tfresource.TestCheckResourceAttr("data.vercel_perimeter.by_id", "authorized_workload.0.project_id", "prj_123"),
					tfresource.TestCheckResourceAttr("data.vercel_perimeter.by_id", "authorized_workload.0.all_projects", "false"),
					tfresource.TestCheckResourceAttr("data.vercel_perimeter.by_id", "authorized_workload.0.enforced", "false"),
					tfresource.TestCheckResourceAttr("data.vercel_perimeter.by_id", "default_route.type", "direct_internet"),
					tfresource.TestCheckResourceAttr("data.vercel_perimeter.by_id", "default_route.secure_compute_network.#", "0"),
					tfresource.TestCheckResourceAttr("data.vercel_perimeter.by_id", "route.#", "0"),
				),
			},
			{
				PreConfig: func() {
					a.mu.Lock()
					defer a.mu.Unlock()
					p := a.find("lookup")
					a.formerName["lookup"] = p.Metadata.ID
					p.Metadata.Name = "lookup-renamed"
				},
				Config:      `data "vercel_perimeter" "old" { name = "lookup" }`,
				ExpectError: regexp.MustCompile(`former name of Perimeter`),
			},
			{
				Config: `data "vercel_perimeter" "both" {
  id   = "pmtr_0000000000000000000000000001"
  name = "lookup"
}`,
				ExpectError: regexp.MustCompile(`Invalid Attribute Combination`),
			},
			{
				PreConfig: func() {
					a.mu.Lock()
					defer a.mu.Unlock()
					for _, p := range a.perimeters {
						p.AuthorizedWorkloads = nil
					}
				},
				Config:      `data "vercel_perimeter" "missing" { name = "does-not-exist" }`,
				ExpectError: regexp.MustCompile(`The Perimeter\s+does not exist`),
			},
		},
	})
}

func TestPerimeterConfigFromInternetPolicy(t *testing.T) {
	cfg := perimeterConfigFromAPI(client.Perimeter{
		Policy: &client.PerimeterPolicy{Internet: &client.PerimeterInternetPolicy{
			AllowedDomains: []string{"b.example.com", "a.example.com"},
			DeniedCIDRs:    []string{"10.0.0.0/8"},
		}},
		DefaultRoute: client.PerimeterTrafficRoute{DirectInternet: &client.PerimeterEmpty{}},
		Routes: []client.PerimeterRouteRule{{
			Match:      client.PerimeterRouteMatch{CIDRs: []string{"203.0.113.0/24"}},
			UseDefault: &client.PerimeterEmpty{},
		}},
	})
	if got := strings.Join(cfg.AllowedDomains, ","); got != "a.example.com,b.example.com" {
		t.Fatalf("allowed domains = %s", got)
	}
	if len(cfg.DeniedCIDRs) != 1 || cfg.BlockAll {
		t.Fatalf("unexpected policy %#v", cfg)
	}
	if cfg.Routes[0].Target.Type != perimeterRouteDefault {
		t.Fatalf("route type = %s", cfg.Routes[0].Target.Type)
	}
	policy := cfg.policyToAPI()
	if policy.User == nil || policy.Internet != nil || len(policy.User.AllowedDomains) != 2 {
		t.Fatalf("policy should be written as user: %#v", policy)
	}
}

func perimeterEnforcedConfig(blocks string) string {
	return fmt.Sprintf("resource \"vercel_perimeter\" \"test\" {\n  name = \"team-baseline\"\n%s\n}\n", blocks)
}

func TestPerimeterEnforcement(t *testing.T) {
	a, c := newPerimeterTestAPI(t)
	enforcedBoth := perimeterEnforcedConfig(`
  authorized_workload {
    all_projects   = true
    workload_types = ["sandbox", "function"]
    enforced       = true
  }
  authorized_workload {
    project_id     = "prj_123"
    workload_types = ["build"]
  }`)
	enforcedSandbox := perimeterEnforcedConfig(`
  authorized_workload {
    all_projects   = true
    workload_types = ["sandbox"]
    enforced       = true
  }
  authorized_workload {
    all_projects   = true
    workload_types = ["function"]
  }`)
	notEnforced := perimeterEnforcedConfig(`
  authorized_workload {
    all_projects   = true
    workload_types = ["sandbox", "function"]
  }`)
	expectEnforced := func(want string) tfresource.TestCheckFunc {
		return func(*terraform.State) error {
			if got := a.enforcedTypes(t, "team-baseline"); got != want {
				return fmt.Errorf("enforced types = %q, want %q", got, want)
			}
			return nil
		}
	}
	expectUpdate := tfresource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
		plancheck.ExpectResourceAction("vercel_perimeter.test", plancheck.ResourceActionUpdate),
	}}
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: projectStaticIPsTestFactories(c),
		CheckDestroy:             a.checkDestroy,
		Steps: []tfresource.TestStep{
			{
				Config: enforcedBoth,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("vercel_perimeter.test", "version", "2"),
					tfresource.TestCheckTypeSetElemNestedAttrs("vercel_perimeter.test", "authorized_workload.*", map[string]string{"all_projects": "true", "enforced": "true"}),
					tfresource.TestCheckTypeSetElemNestedAttrs("vercel_perimeter.test", "authorized_workload.*", map[string]string{"project_id": "prj_123", "enforced": "false"}),
					expectEnforced("function,sandbox"),
				),
			},
			{Config: enforcedBoth, PlanOnly: true},
			{
				// Enforcement stopped outside Terraform shows as a diff and is restored.
				PreConfig:        func() { a.setEnforced("team-baseline", false) },
				Config:           enforcedBoth,
				ConfigPlanChecks: expectUpdate,
				Check:            expectEnforced("function,sandbox"),
			},
			{Config: enforcedSandbox, Check: expectEnforced("sandbox")},
			{Config: enforcedSandbox, PlanOnly: true},
			{
				ResourceName:            "vercel_perimeter.test",
				ImportState:             true,
				ImportStateId:           "team_123/team-baseline",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"change_message"},
			},
			{
				// A config without enforced stops enforcement, with a diff.
				Config:           notEnforced,
				ConfigPlanChecks: expectUpdate,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckTypeSetElemNestedAttrs("vercel_perimeter.test", "authorized_workload.*", map[string]string{"all_projects": "true", "enforced": "false"}),
					expectEnforced(""),
				),
			},
			{
				// Enforcement started outside Terraform shows as a diff.
				PreConfig:        func() { a.setEnforced("team-baseline", true) },
				Config:           notEnforced,
				ConfigPlanChecks: expectUpdate,
				Check:            expectEnforced(""),
			},
			{Config: perimeterEnforcedConfig("")},
		},
	})
}

func TestPerimeterEnforcementConflictOnCreate(t *testing.T) {
	a, c := newPerimeterTestAPI(t)
	config := `
resource "vercel_perimeter" "holder" {
  name = "team-edge"
  authorized_workload {
    all_projects   = true
    workload_types = ["sandbox"]
    enforced       = true
  }
}

resource "vercel_perimeter" "test" {
  name       = "team-baseline"
  depends_on = [vercel_perimeter.holder]
  authorized_workload {
    all_projects   = true
    workload_types = ["sandbox"]
    enforced       = true
  }
}
`
	tfresource.UnitTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: projectStaticIPsTestFactories(c),
		CheckDestroy:             a.checkDestroy,
		Steps: []tfresource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`(?s)was created, but\s+enforcement\s+could\s+not\s+be\s+turned\s+on.*team-edge\s+is\s+already\s+enforced\s+for\s+sandbox in\s+this\s+team\.\s+Only.*terraform\s+untaint`),
			},
			{
				// The failed create leaves the resource tainted.
				RefreshState:       true,
				ExpectNonEmptyPlan: true,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("vercel_perimeter.test", "version", "1"),
					tfresource.TestCheckTypeSetElemNestedAttrs("vercel_perimeter.test", "authorized_workload.*", map[string]string{"all_projects": "true", "enforced": "false"}),
					func(*terraform.State) error {
						if got := a.enforcedTypes(t, "team-baseline"); got != "" {
							return fmt.Errorf("enforced types = %q, want none", got)
						}
						return nil
					},
				),
			},
			{
				PreConfig: func() {
					a.mu.Lock()
					defer a.mu.Unlock()
					for _, p := range a.perimeters {
						p.AuthorizedWorkloads = nil
					}
				},
				RefreshState:       true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}
