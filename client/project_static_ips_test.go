package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func staticIPsTestServer(t *testing.T, handle func(w http.ResponseWriter, r *http.Request) bool) *httptest.Server {
	t.Helper()
	networks := map[string]string{
		"/v1/connect/networks/sn-iad": `{"id":"sn-iad","region":"iad1","egressIpAddresses":["203.0.113.2","203.0.113.1"]}`,
		"/v1/connect/networks/sn-sfo": `{"id":"sn-sfo","region":"sfo1","egressIpAddresses":["198.51.100.1"]}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("teamId"); got != "team_123" {
			t.Fatalf("teamId = %q, want team_123", got)
		}
		w.Header().Set("Content-Type", "application/json")
		if handle(w, r) {
			return
		}
		if body, ok := networks[r.URL.Path]; ok && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(body))
			return
		}
		t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestGetProjectStaticIPs(t *testing.T) {
	server := staticIPsTestServer(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet || r.URL.Path != "/v9/projects/prj_123" {
			return false
		}
		_, _ = w.Write([]byte(`{
			"id": "prj_123",
			"staticIps": {"enabled": true},
			"connectConfigurations": [
				{"connectConfigurationId": "sn-iad", "dc": "iad1", "envId": "production", "passive": false, "buildsEnabled": false},
				{"connectConfigurationId": "sn-iad", "dc": "iad1", "envId": "preview", "passive": false, "buildsEnabled": false},
				{"connectConfigurationId": "sn-sfo", "envId": "production", "passive": false, "buildsEnabled": true},
				{"connectConfigurationId": "sn-old", "dc": "cle1", "envId": "production", "passive": true, "buildsEnabled": false},
				{"connectConfigurationId": "private-network", "envId": "production", "passive": false, "buildsEnabled": false}
			]
		}`))
		return true
	})

	out, err := New("TOKEN").WithBaseURL(server.URL).GetProjectStaticIPs(context.Background(), "prj_123", "team_123")
	if err != nil {
		t.Fatalf("GetProjectStaticIPs() error = %v", err)
	}
	want := ProjectStaticIPs{
		TeamID:    "team_123",
		ProjectID: "prj_123",
		Enabled:   true,
		Builds:    true,
		Regions:   []string{"iad1", "sfo1"},
		IPAddresses: map[string][]string{
			"iad1": {"203.0.113.1", "203.0.113.2"},
			"sfo1": {"198.51.100.1"},
		},
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("out = %#v, want %#v", out, want)
	}
}

func TestGetProjectStaticIPsDisabled(t *testing.T) {
	server := staticIPsTestServer(t, func(w http.ResponseWriter, r *http.Request) bool {
		_, _ = w.Write([]byte(`{"id":"prj_123"}`))
		return true
	})

	out, err := New("TOKEN").WithBaseURL(server.URL).GetProjectStaticIPs(context.Background(), "prj_123", "team_123")
	if err != nil {
		t.Fatalf("GetProjectStaticIPs() error = %v", err)
	}
	if out.Enabled || out.Builds || len(out.Regions) != 0 || len(out.IPAddresses) != 0 {
		t.Fatalf("out = %#v, want disabled", out)
	}
}

func TestGetProjectStaticIPsRedactsResponse(t *testing.T) {
	const secret = "bypass-secret-fixture"
	for _, body := range []string{
		`{"id":"prj_123","protectionBypass":{"` + secret + `":{"scope":"automation-bypass"}},"staticIps":"not-an-object"}`,
		`{"id":"prj_123","protectionBypass":{"` + secret + `":`,
	} {
		server := staticIPsTestServer(t, func(w http.ResponseWriter, r *http.Request) bool {
			_, _ = w.Write([]byte(body))
			return true
		})
		_, err := New("TOKEN").WithBaseURL(server.URL).GetProjectStaticIPs(context.Background(), "prj_123", "team_123")
		if err == nil || strings.Contains(err.Error(), secret) {
			t.Fatalf("sensitive response was not redacted: %v", err)
		}
	}
}

func TestGetProjectStaticIPsNetworkNotFound(t *testing.T) {
	server := staticIPsTestServer(t, func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/v9/projects/prj_123":
			_, _ = w.Write([]byte(`{"id":"prj_123","staticIps":{"enabled":true},"connectConfigurations":[{"connectConfigurationId":"sn-missing","envId":"production"}]}`))
		case "/v1/connect/networks/sn-missing":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"Network not found"}}`))
		default:
			return false
		}
		return true
	})

	out, err := New("TOKEN").WithBaseURL(server.URL).GetProjectStaticIPs(context.Background(), "prj_123", "team_123")
	var missingNetwork *ProjectStaticIPsNetworkNotFoundError
	if !errors.As(err, &missingNetwork) || missingNetwork.NetworkID != "sn-missing" || NotFound(err) {
		t.Fatalf("GetProjectStaticIPs() error = %v, want a missing network error that is not a project 404", err)
	}
	if !out.Enabled || out.ProjectID != "prj_123" {
		t.Fatalf("GetProjectStaticIPs() lost the billed project configuration: %#v", out)
	}
}

func TestGetProjectStaticIPsProjectNotFound(t *testing.T) {
	server := staticIPsTestServer(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/v9/projects/prj_123" {
			t.Errorf("unexpected request: %s", r.URL)
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"Project not found"}}`))
		return true
	})
	_, err := New("TOKEN").WithBaseURL(server.URL).GetProjectStaticIPs(context.Background(), "prj_123", "team_123")
	if !NotFound(err) {
		t.Fatalf("GetProjectStaticIPs() error = %v, want a project 404", err)
	}
}

func TestUpdateProjectStaticIPs(t *testing.T) {
	var payload map[string]any
	server := staticIPsTestServer(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPatch || r.URL.Path != "/v1/projects/prj_123/shared-connect-links" {
			return false
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("Decode() error = %v", err)
		}
		_, _ = w.Write([]byte(`[{"connectConfigurationId":"sn-iad","dc":"iad1","envId":"production","passive":false,"buildsEnabled":false}]`))
		return true
	})

	regions := []string{"iad1"}
	builds := false
	out, err := New("TOKEN").WithBaseURL(server.URL).UpdateProjectStaticIPs(context.Background(), UpdateProjectStaticIPsRequest{
		TeamID:    "team_123",
		ProjectID: "prj_123",
		Regions:   &regions,
		Builds:    &builds,
	})
	if err != nil {
		t.Fatalf("UpdateProjectStaticIPs() error = %v", err)
	}
	wantPayload := map[string]any{"regions": []any{"iad1"}, "builds": false}
	if !reflect.DeepEqual(payload, wantPayload) {
		t.Fatalf("payload = %#v, want %#v", payload, wantPayload)
	}
	if !reflect.DeepEqual(out.IPAddresses, map[string][]string{"iad1": {"203.0.113.1", "203.0.113.2"}}) {
		t.Fatalf("IPAddresses = %#v", out.IPAddresses)
	}
}

func TestDisconnectProjectStaticIPs(t *testing.T) {
	var payload map[string]any
	server := staticIPsTestServer(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPatch || r.URL.Path != "/v1/projects/prj_123/shared-connect-links" {
			return false
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("Decode() error = %v", err)
		}
		_, _ = w.Write([]byte(`[{"connectConfigurationId":"sn-missing","dc":"iad1","envId":"production","passive":false,"buildsEnabled":false}]`))
		return true
	})

	if err := New("TOKEN").WithBaseURL(server.URL).DisconnectProjectStaticIPs(context.Background(), "prj_123", "team_123"); err != nil {
		t.Fatalf("DisconnectProjectStaticIPs() error = %v", err)
	}
	want := map[string]any{"regions": []any{}, "builds": false}
	if !reflect.DeepEqual(payload, want) {
		t.Fatalf("payload = %#v, want %#v", payload, want)
	}
}

func TestSetProjectStaticIPsEnabled(t *testing.T) {
	var payload map[string]any
	server := staticIPsTestServer(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPatch || r.URL.Path != "/v9/projects/prj_123" {
			return false
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("Decode() error = %v", err)
		}
		_, _ = w.Write([]byte(`{"id":"prj_123"}`))
		return true
	})

	if err := New("TOKEN").WithBaseURL(server.URL).SetProjectStaticIPsEnabled(context.Background(), "prj_123", "team_123", true); err != nil {
		t.Fatalf("SetProjectStaticIPsEnabled() error = %v", err)
	}
	want := map[string]any{"staticIps": map[string]any{"enabled": true}}
	if !reflect.DeepEqual(payload, want) {
		t.Fatalf("payload = %#v, want %#v", payload, want)
	}
}
