package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

const oauthAppResponse = `{
	"id":"cl_123",
	"appId":"cl_123",
	"clientId":"cl_123",
	"teamId":"team_123",
	"name":"My App",
	"slug":"my-app",
	"description":"An app",
	"homePageUri":"https://example.com",
	"redirectUris":["https://example.com/callback"],
	"scopes":["openid"],
	"clientSecrets":[{"id":"sec_123","lastFourChars":"abcd","createdAt":"2026-01-01T00:00:00.000Z"}],
	"team":{"id":"team_123","slug":"my-team","name":"My Team"}
}`

func oauthAppServer(t *testing.T, method, path string, status int, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method || r.URL.Path != path {
			t.Errorf("request = %s %s, want %s %s", r.Method, r.URL.Path, method, path)
		}
		if teamID := r.URL.Query().Get("teamId"); teamID != "team_123" {
			t.Errorf("teamId = %q, want team_123", teamID)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestCreateOAuthApp(t *testing.T) {
	server := oauthAppServer(t, http.MethodPost, "/v1/apps", http.StatusCreated, oauthAppResponse)

	app, err := New("TOKEN").WithBaseURL(server.URL).CreateOAuthApp(context.Background(), CreateOAuthAppRequest{
		TeamID: "team_123",
		Name:   "My App",
		Slug:   "my-app",
	})
	if err != nil {
		t.Fatalf("CreateOAuthApp() error = %v", err)
	}
	assertOAuthAppResponse(t, app)
}

func TestGetOAuthAppReadsUnwrappedApp(t *testing.T) {
	server := oauthAppServer(t, http.MethodGet, "/v1/apps/cl_123", http.StatusOK, oauthAppResponse)

	app, err := New("TOKEN").WithBaseURL(server.URL).GetOAuthApp(context.Background(), "cl_123", "team_123")
	if err != nil {
		t.Fatalf("GetOAuthApp() error = %v", err)
	}
	assertOAuthAppResponse(t, app)
}

func TestGetOAuthAppRejectsPublicProfile(t *testing.T) {
	server := oauthAppServer(t, http.MethodGet, "/v1/apps/cl_123", http.StatusOK, `{
		"id":"cl_123",
		"name":"My App",
		"slug":"my-app",
		"team":{"id":"team_123","slug":"my-team","name":"My Team"}
	}`)

	_, err := New("TOKEN").WithBaseURL(server.URL).GetOAuthApp(context.Background(), "cl_123", "team_123")
	var apiErr APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusForbidden {
		t.Fatalf("GetOAuthApp() error = %v, want 403 APIError", err)
	}
	if OAuthAppNotFound(err) {
		t.Fatalf("GetOAuthApp() error = %v, must not be treated as not found", err)
	}
}

func TestGetOAuthAppNotFound(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"v1 not_found":          {http.StatusNotFound, `{"error":{"code":"not_found","message":"App not found."}}`},
		"legacy invalid_client": {http.StatusBadRequest, `{"error":{"code":"invalid_client","message":"Invalid client."}}`},
	} {
		t.Run(name, func(t *testing.T) {
			server := oauthAppServer(t, http.MethodGet, "/v1/apps/cl_123", tc.status, tc.body)

			_, err := New("TOKEN").WithBaseURL(server.URL).GetOAuthApp(context.Background(), "cl_123", "team_123")
			if !OAuthAppNotFound(err) {
				t.Fatalf("GetOAuthApp() error = %v, want OAuthAppNotFound", err)
			}
		})
	}
}

func TestUpdateOAuthAppSendsNullsToClearFields(t *testing.T) {
	var got map[string]json.RawMessage
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != "/v1/apps/cl_123" {
			t.Errorf("request = %s %s, want PATCH /v1/apps/cl_123", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("Decode() error = %v", err)
		}
		_, _ = w.Write([]byte(oauthAppResponse))
	}))
	t.Cleanup(server.Close)

	app, err := New("TOKEN").WithBaseURL(server.URL).UpdateOAuthApp(context.Background(), UpdateOAuthAppRequest{
		TeamID:   "team_123",
		ClientID: "cl_123",
		Name:     "My App",
		Slug:     "my-app",
	})
	if err != nil {
		t.Fatalf("UpdateOAuthApp() error = %v", err)
	}
	if string(got["homePageUri"]) != "null" || string(got["privacyPolicyUrl"]) != "null" {
		t.Fatalf("update request = %v, want explicit nulls", got)
	}
	assertOAuthAppResponse(t, app)
}

func TestDeleteOAuthApp(t *testing.T) {
	server := oauthAppServer(t, http.MethodDelete, "/v1/apps/cl_123", http.StatusNoContent, "")

	if err := New("TOKEN").WithBaseURL(server.URL).DeleteOAuthApp(context.Background(), "cl_123", "team_123"); err != nil {
		t.Fatalf("DeleteOAuthApp() error = %v", err)
	}
}

func TestCreateOAuthAppSecret(t *testing.T) {
	server := oauthAppServer(t, http.MethodPost, "/v1/apps/cl_123/secrets", http.StatusCreated, `{
		"id":"sec_456",
		"appId":"cl_123",
		"clientId":"cl_123",
		"clientSecret":"supersecretwxyz",
		"lastFourChars":"wxyz",
		"createdAt":"2026-01-01T00:00:00.000Z"
	}`)

	secret, err := New("TOKEN").WithBaseURL(server.URL).CreateOAuthAppSecret(context.Background(), "cl_123", "team_123")
	if err != nil {
		t.Fatalf("CreateOAuthAppSecret() error = %v", err)
	}
	if secret.ID != "sec_456" || secret.LastFourChars != "wxyz" || secret.ClientSecret != "supersecretwxyz" {
		t.Fatalf("secret = %#v", secret)
	}
}

func TestDeleteOAuthAppSecretByID(t *testing.T) {
	server := oauthAppServer(t, http.MethodDelete, "/v1/apps/cl_123/secrets/sec_123", http.StatusNoContent, "")

	if err := New("TOKEN").WithBaseURL(server.URL).DeleteOAuthAppSecret(context.Background(), "cl_123", "sec_123", "team_123"); err != nil {
		t.Fatalf("DeleteOAuthAppSecret() error = %v", err)
	}
}

func assertOAuthAppResponse(t *testing.T, app OAuthApp) {
	t.Helper()
	if app.ClientID != "cl_123" || app.TeamID != "team_123" || app.Name != "My App" || app.Slug != "my-app" {
		t.Fatalf("app = %#v", app)
	}
	if len(app.RedirectURIs) != 1 || len(app.ClientSecrets) != 1 || app.ClientSecrets[0].ID != "sec_123" || app.ClientSecrets[0].LastFourChars != "abcd" {
		t.Fatalf("app details = %#v", app)
	}
}
