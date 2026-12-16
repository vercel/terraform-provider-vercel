package client

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestDomainAvoidsUnintendedWrites(t *testing.T) {
	for _, tc := range []struct {
		name, path      string
		status          int
		body, wantError string
		remove          bool
	}{
		{
			name: "existing domain needs import", path: "/v5/domains/example.com",
			status: 200, body: `{"domain":{"name":"example.com","zone":true}}`, wantError: "import",
		},
		{
			name: "lookup failed", path: "/v5/domains/example.com",
			status: 403, body: `{"error":{"code":"forbidden"}}`, wantError: "forbidden",
		},
		{
			name: "ambiguous lookup", path: "/v5/domains/example.com",
			status: 404, body: `{"error":{"code":"not_found"}}`, wantError: "checking for existing domain",
		},
		{
			name: "attached project", path: "/v1/domains/example.com/project-domains", remove: true,
			status: 200, body: `{"projectDomains":[{"name":"www.example.com"}]}`, wantError: "www.example.com",
		},
		{
			name: "unknown project mappings", path: "/v1/domains/example.com/project-domains", remove: true,
			status: 200, body: `{}`, wantError: "did not return project domains",
		},
		{
			name: "cannot list projects", path: "/v1/domains/example.com/project-domains", remove: true,
			status: 403, body: `{"error":{"code":"forbidden"}}`, wantError: "forbidden",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := New("test").WithTeam(Team{ID: "team_default"})
			c.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodGet || r.URL.Path != tc.path || r.URL.Query().Get("teamId") != "team_explicit" {
					t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})

			var err error
			if tc.remove {
				err = c.DeleteDomain(t.Context(), "example.com", "team_explicit")
			} else {
				_, err = c.CreateDomain(t.Context(), "example.com", "team_explicit", nil)
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("got %v, want error containing %q", err, tc.wantError)
			}
		})
	}
}

func TestDeleteDomainRejectsDelegatedSubdomain(t *testing.T) {
	c := New("test")
	c.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected request for delegated subdomain: %s %s", r.Method, r.URL)
		return nil, nil
	})
	if err := c.DeleteDomain(t.Context(), "blog.example.co.uk", "team_test"); err == nil {
		t.Fatal("expected deletion of delegated subdomain to fail")
	}
}

func TestDeleteDomainNotFound(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		missing    bool
	}{
		{"domain gone", `{"error":{"code":"not_found","name":"example.com"}}`, true},
		{"different domain", `{"error":{"code":"not_found","name":"other.com"}}`, false},
		{"empty response", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := New("test")
			c.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodGet {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"projectDomains":[]}`))}, nil
				}
				return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			if err := c.DeleteDomain(t.Context(), "example.com", "team_test"); (err == nil) != tc.missing {
				t.Fatalf("DeleteDomain() = %v, missing = %t", err, tc.missing)
			}
		})
	}
}
