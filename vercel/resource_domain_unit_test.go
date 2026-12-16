package vercel

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

func TestDomainImportRequiresApex(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v5/domains/example.co.uk" {
			t.Errorf("unexpected lookup: %s", req.URL.Path)
		}
		fmt.Fprint(w, `{"domain":{"name":"example.co.uk","id":"dom_123"}}`)
	}))
	defer server.Close()

	ctx := t.Context()
	r := &domainResource{client: client.New("test").WithBaseURL(server.URL)}
	for _, name := range []string{"example.co.uk", "blog.example.co.uk", "co.uk"} {
		resp := resource.ImportStateResponse{State: tfsdk.State{Schema: *schemaOf(ctx, r)}}
		r.ImportState(ctx, resource.ImportStateRequest{ID: "team_test/" + name}, &resp)
		if resp.Diagnostics.HasError() != (name != "example.co.uk") {
			t.Errorf("import %q: unexpected diagnostics: %v", name, resp.Diagnostics)
		}
	}
}

func TestDomainReadNotFound(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		removed    bool
	}{
		{"missing domain", `{"error":{"code":"not_found","name":"example.com"}}`, true},
		{"ambiguous response", `{"error":{"code":"not_found","message":"Resource not found"}}`, false},
		{"different name", `{"error":{"code":"not_found","name":"other.com"}}`, false},
		{"empty response", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()

			ctx := t.Context()
			r := &domainResource{client: client.New("test").WithBaseURL(server.URL)}
			state := tfsdk.State{Schema: *schemaOf(ctx, r)}
			if diags := setDomainState(ctx, &state, client.Domain{Name: "example.com", ID: "dom_123"}); diags.HasError() {
				t.Fatal(diags)
			}
			resp := resource.ReadResponse{State: state}
			r.Read(ctx, resource.ReadRequest{State: state}, &resp)
			if resp.Diagnostics.HasError() == tc.removed || resp.State.Raw.IsNull() != tc.removed {
				t.Fatalf("removed = %t, diagnostics = %v", resp.State.Raw.IsNull(), resp.Diagnostics)
			}
		})
	}
}

func TestDomainWaitsForAssignedNameservers(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v5/domains/example.com" || req.URL.Query().Get("teamId") != "team_test" {
			t.Errorf("unexpected lookup: %s", req.URL)
		}
		fmt.Fprint(w, `{"domain":{"id":"dom_123","name":"example.com","zone":true,"intendedNameservers":["ns1.example.net"]}}`)
	}))
	defer server.Close()

	ctx := t.Context()
	r := &domainResource{client: client.New("test").WithBaseURL(server.URL)}
	state := tfsdk.State{Schema: *schemaOf(ctx, r)}
	added := client.Domain{Name: "example.com", ID: "dom_123", TeamID: "team_test", Zone: true}
	if diags := r.setDomainStateAfterWrite(ctx, &state, added, true); diags.HasError() {
		t.Fatal(diags)
	}
	var result domainModel
	if diags := state.Get(ctx, &result); diags.HasError() || len(result.IntendedNameservers.Elements()) != 1 {
		t.Fatalf("nameservers = %s, diagnostics = %v", result.IntendedNameservers, diags)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if diags := r.setDomainStateAfterWrite(cancelled, &state, added, true); !diags.HasError() {
		t.Fatal("expected cancelled wait to fail")
	}
	if diags := state.Get(ctx, &result); diags.HasError() || result.ID.ValueString() != added.ID || len(result.IntendedNameservers.Elements()) != 0 {
		t.Fatalf("expected pending domain in state after cancellation: %v, %v", result, diags)
	}
}
