package client_test

import (
	"context"
	"net/http"
	"testing"

	vercelclient "github.com/vercel/terraform-provider-vercel/v5/client"
)

func TestUpdateDeploymentRetention(t *testing.T) {
	t.Parallel()

	calls := 0
	client := newFeatureFlagTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch r.Method {
		case "GET":
			assertDeploymentRetentionQuery(t, r, "team_123", "")
			_, _ = w.Write([]byte(`{"name":"deployment-retention","value":{"previewDays":180,"productionDays":365,"canceledDays":30,"erroredDays":90,"productionDeploymentsToKeep":20}}`))
		case "PATCH":
			assertRequest(t, r, "PATCH", "/v1/settings/deployment-retention", "team_123", map[string]any{
				"target": map[string]any{"level": "project", "id": "prj_123"},
				"value": map[string]any{
					"previewDays":                 7,
					"productionDays":              36500,
					"canceledDays":                30,
					"erroredDays":                 365,
					"productionDeploymentsToKeep": 20,
				},
			})
			_, _ = w.Write([]byte(`{"name":"deployment-retention","value":{"previewDays":7,"productionDays":36500,"canceledDays":30,"erroredDays":365,"productionDeploymentsToKeep":20},"isInherited":false}`))
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL)
		}
	})

	got, err := client.UpdateDeploymentRetention(context.Background(), vercelclient.UpdateDeploymentRetentionRequest{
		DeploymentRetention: vercelclient.DeploymentRetentionRequest{
			ExpirationPreview:    "1w",
			ExpirationProduction: "unlimited",
			ExpirationErrored:    "1y",
		},
		ProjectID: "prj_123",
		TeamID:    "team_123",
	})
	if err != nil {
		t.Fatalf("UpdateDeploymentRetention returned error: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 requests, got %d", calls)
	}
	want := vercelclient.DeploymentExpirationResponse{
		DeploymentExpiration: vercelclient.DeploymentExpiration{
			ExpirationPreview:    7,
			ExpirationProduction: 36500,
			ExpirationCanceled:   30,
			ExpirationErrored:    365,
		},
		TeamID: "team_123",
	}
	if got != want {
		t.Fatalf("expected %+v, got %+v", want, got)
	}
}

func TestDeploymentRetentionOptionsRoundTrip(t *testing.T) {
	t.Parallel()

	if len(vercelclient.DeploymentRetentionStringToDays) != len(vercelclient.DeploymentRetentionDaysToString) {
		t.Fatalf("retention maps differ in size")
	}
	for option, days := range vercelclient.DeploymentRetentionStringToDays {
		if got := vercelclient.DeploymentRetentionDaysToString[days]; got != option {
			t.Fatalf("expected %d days to read as %s, got %q", days, option, got)
		}
	}
	for option, days := range map[string]int{"2w": 14, "2y": 730, "3y": 1095} {
		if got := vercelclient.DeploymentRetentionStringToDays[option]; got != days {
			t.Fatalf("expected %s to be %d days, got %d", option, days, got)
		}
	}
}

func TestUpdateDeploymentRetentionRejectsUnknownOption(t *testing.T) {
	t.Parallel()

	client := newFeatureFlagTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL)
		}
		_, _ = w.Write([]byte(`{"name":"deployment-retention","value":{"previewDays":180,"productionDays":365,"canceledDays":30,"erroredDays":90,"productionDeploymentsToKeep":10}}`))
	})

	_, err := client.UpdateDeploymentRetention(context.Background(), vercelclient.UpdateDeploymentRetentionRequest{
		DeploymentRetention: vercelclient.DeploymentRetentionRequest{ExpirationPreview: "5y"},
		ProjectID:           "prj_123",
		TeamID:              "team_123",
	})
	if err == nil {
		t.Fatal("expected an error for an unknown retention option")
	}
}

func TestGetDeploymentRetentionUsesDefaultTeam(t *testing.T) {
	t.Parallel()

	client := newFeatureFlagTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/user":
			_, _ = w.Write([]byte(`{"user":{"id":"user_123","defaultTeamId":"team_default"}}`))
		case "/v1/settings/deployment-retention":
			assertDeploymentRetentionQuery(t, r, "team_default", "true")
			_, _ = w.Write([]byte(`{"name":"deployment-retention","value":{"previewDays":1,"productionDays":60,"canceledDays":7,"erroredDays":36500,"productionDeploymentsToKeep":10}}`))
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL)
		}
	})

	got, err := client.GetDeploymentRetention(context.Background(), "prj_123", "")
	if err != nil {
		t.Fatalf("GetDeploymentRetention returned error: %v", err)
	}
	want := vercelclient.DeploymentExpirationResponse{
		DeploymentExpiration: vercelclient.DeploymentExpiration{
			ExpirationPreview:    1,
			ExpirationProduction: 60,
			ExpirationCanceled:   7,
			ExpirationErrored:    36500,
		},
	}
	if got != want {
		t.Fatalf("expected %+v, got %+v", want, got)
	}
}

func TestGetDeploymentRetentionNotDeclaredIsUnlimited(t *testing.T) {
	t.Parallel()

	client := newFeatureFlagTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assertDeploymentRetentionQuery(t, r, "team_123", "true")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"setting_not_declared","message":"No declaration"}}`))
	})

	got, err := client.GetDeploymentRetention(context.Background(), "prj_123", "team_123")
	if err != nil {
		t.Fatalf("GetDeploymentRetention returned error: %v", err)
	}
	want := vercelclient.DeploymentExpirationResponse{
		DeploymentExpiration: vercelclient.DeploymentExpiration{
			ExpirationPreview:    36500,
			ExpirationProduction: 36500,
			ExpirationCanceled:   36500,
			ExpirationErrored:    36500,
		},
		TeamID: "team_123",
	}
	if got != want {
		t.Fatalf("expected %+v, got %+v", want, got)
	}
}

func TestGetDeploymentRetentionNotFound(t *testing.T) {
	t.Parallel()

	client := newFeatureFlagTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"Project not found"}}`))
	})

	_, err := client.GetDeploymentRetention(context.Background(), "prj_123", "team_123")
	if !vercelclient.NotFound(err) {
		t.Fatalf("expected a not found error, got %v", err)
	}
}

func assertDeploymentRetentionQuery(t *testing.T, r *http.Request, teamID, raw string) {
	t.Helper()

	if r.Method != "GET" || r.URL.Path != "/v1/settings/deployment-retention" {
		t.Fatalf("unexpected request %s %s", r.Method, r.URL)
	}
	query := r.URL.Query()
	for key, want := range map[string]string{"level": "project", "id": "prj_123", "teamId": teamID, "raw": raw} {
		if got := query.Get(key); got != want {
			t.Fatalf("expected %s=%q, got %q", key, want, got)
		}
	}
}
