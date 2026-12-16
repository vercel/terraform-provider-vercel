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
