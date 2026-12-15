package vercel

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

func TestProviderCredentials(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config providerData
		env    map[string]string
		want   providerCredentials
	}{
		{
			name:   "configured API token over OIDC environment",
			config: providerData{APIToken: types.StringValue("config-token")},
			env:    map[string]string{oidcTokenEnv: "env-oidc-token"},
			want:   providerCredentials{apiToken: "config-token"},
		},
		{
			name:   "configured OIDC token over API token environment",
			config: providerData{OIDCToken: types.StringValue("config-oidc-token")},
			env:    map[string]string{"VERCEL_API_TOKEN": "env-token"},
			want:   providerCredentials{oidcToken: "config-oidc-token"},
		},
		{
			name:   "configured OIDC token file over environment",
			config: providerData{OIDCTokenFilePath: types.StringValue("/config/token")},
			env:    map[string]string{"VERCEL_API_TOKEN": "env-token", oidcTokenEnv: "env-oidc-token"},
			want:   providerCredentials{oidcTokenFilePath: "/config/token"},
		},
		{
			name: "API token environment over OIDC environment",
			env:  map[string]string{"VERCEL_API_TOKEN": "env-token", oidcTokenEnv: "env-oidc-token", oidcTokenFilePathEnv: "/env/token"},
			want: providerCredentials{apiToken: "env-token"},
		},
		{
			name: "OIDC token environment over OIDC token file environment",
			env:  map[string]string{oidcTokenEnv: "env-oidc-token", oidcTokenFilePathEnv: "/env/token"},
			want: providerCredentials{oidcToken: "env-oidc-token"},
		},
		{
			name: "OIDC token file environment",
			env:  map[string]string{oidcTokenFilePathEnv: "/env/token"},
			want: providerCredentials{oidcTokenFilePath: "/env/token"},
		},
		{
			name:   "configured API token over Terraform Cloud token",
			config: providerData{APIToken: types.StringValue("config-token")},
			env:    map[string]string{tfcWorkloadIdentityTokenEnv: "tfc-token"},
			want:   providerCredentials{apiToken: "config-token"},
		},
		{
			name: "API token environment over Terraform Cloud token",
			env:  map[string]string{"VERCEL_API_TOKEN": "env-token", tfcWorkloadIdentityTokenEnv: "tfc-token"},
			want: providerCredentials{apiToken: "env-token"},
		},
		{
			name: "OIDC token environment over Terraform Cloud token",
			env:  map[string]string{oidcTokenEnv: "env-oidc-token", tfcWorkloadIdentityTokenEnv: "tfc-token"},
			want: providerCredentials{oidcToken: "env-oidc-token"},
		},
		{
			name: "OIDC token file environment over Terraform Cloud token",
			env:  map[string]string{oidcTokenFilePathEnv: "/env/token", tfcWorkloadIdentityTokenEnv: "tfc-token"},
			want: providerCredentials{oidcTokenFilePath: "/env/token"},
		},
		{
			name: "Terraform Cloud token",
			env:  map[string]string{tfcWorkloadIdentityTokenEnv: "tfc-token"},
			want: providerCredentials{oidcToken: "tfc-token"},
		},
		{
			name: "untagged Terraform Cloud token",
			env:  map[string]string{"TFC_WORKLOAD_IDENTITY_TOKEN": "tfc-token"},
		},
		{name: "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, name := range []string{"VERCEL_API_TOKEN", oidcTokenEnv, oidcTokenFilePathEnv, tfcWorkloadIdentityTokenEnv, "TFC_WORKLOAD_IDENTITY_TOKEN"} {
				t.Setenv(name, tc.env[name])
			}
			if got := tc.config.credentials(); got != tc.want {
				t.Fatalf("credentials() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestProviderCredentialsReadOIDCTokenFileOnEveryCall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	credentials := providerCredentials{oidcTokenFilePath: path}

	for _, token := range []string{"oidc-token-1", "oidc-token-2"} {
		if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := credentials.oidcSubjectToken()
		if err != nil || got != token {
			t.Fatalf("oidcSubjectToken() = %q, %v, want %q", got, err, token)
		}
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := credentials.oidcSubjectToken(); err == nil {
		t.Fatal("oidcSubjectToken() error = nil, want an error for a missing file")
	}
}

func TestProviderConfigWithoutNetworkAccess(t *testing.T) {
	ctx := context.Background()
	server := providerserver.NewProtocol6(New())()
	schemas, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	typ := schemas.Provider.ValueType()

	for _, tc := range []struct {
		name                 string
		config               map[string]string
		unknown              []string
		env                  map[string]string
		wantValidateError    string
		wantConfigureError   string
		wantConfigureWarning string
	}{
		{
			name:              "API token and OIDC token",
			config:            map[string]string{"api_token": "token", "oidc_token": "oidc-token"},
			wantValidateError: "Invalid Attribute Combination",
		},
		{
			name:              "OIDC token and OIDC token file",
			config:            map[string]string{"oidc_token": "oidc-token", "oidc_token_file_path": "/token"},
			wantValidateError: "Invalid Attribute Combination",
		},
		{
			name:               "OIDC token without team",
			config:             map[string]string{"oidc_token": "oidc-token", "oidc_policy_id": "pol_123"},
			wantConfigureError: "Unable to find team",
		},
		{
			name:               "OIDC token file without team",
			config:             map[string]string{"oidc_token_file_path": "/token"},
			wantConfigureError: "Unable to find team",
		},
		{
			name:               "Terraform Cloud token without team",
			env:                map[string]string{tfcWorkloadIdentityTokenEnv: "tfc-token"},
			wantConfigureError: "Unable to find team",
		},
		{
			name:                 "OIDC token with unknown team",
			config:               map[string]string{"oidc_token": "oidc-token"},
			unknown:              []string{"team"},
			wantConfigureWarning: "Unable to create client",
		},
		{
			name:               "no credentials",
			config:             map[string]string{"team": "acme"},
			wantConfigureError: "Unable to find api_token",
		},
		{
			name: "API token environment",
			env:  map[string]string{"VERCEL_API_TOKEN": "abcdefghijklmnopqrstuvwx"},
		},
		{
			name:                 "API token environment over OIDC environment",
			env:                  map[string]string{"VERCEL_API_TOKEN": "abcdefghijklmnopqrstuvwx", oidcTokenEnv: "oidc-token"},
			wantConfigureWarning: "Not authenticating with OIDC",
		},
		{
			name:   "configured API token over OIDC environment",
			config: map[string]string{"api_token": "abcdefghijklmnopqrstuvwx"},
			env:    map[string]string{oidcTokenFilePathEnv: "/token"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, name := range []string{"VERCEL_API_TOKEN", oidcTokenEnv, oidcTokenFilePathEnv, oidcPolicyIDEnv, tfcWorkloadIdentityTokenEnv} {
				t.Setenv(name, tc.env[name])
			}
			attributes := map[string]tftypes.Value{}
			for name, attributeType := range typ.(tftypes.Object).AttributeTypes {
				attributes[name] = tftypes.NewValue(attributeType, nil)
				if value, ok := tc.config[name]; ok {
					attributes[name] = tftypes.NewValue(attributeType, value)
				}
			}
			for _, name := range tc.unknown {
				attributes[name] = tftypes.NewValue(typ.(tftypes.Object).AttributeTypes[name], tftypes.UnknownValue)
			}
			config, err := tfprotov6.NewDynamicValue(typ, tftypes.NewValue(typ, attributes))
			if err != nil {
				t.Fatal(err)
			}

			validated, err := server.ValidateProviderConfig(ctx, &tfprotov6.ValidateProviderConfigRequest{Config: &config})
			if err != nil {
				t.Fatal(err)
			}
			if got := diagnosticSummary(validated.Diagnostics, tfprotov6.DiagnosticSeverityError); got != tc.wantValidateError {
				t.Fatalf("validation error = %q, want %q: %v", got, tc.wantValidateError, validated.Diagnostics)
			}
			if tc.wantValidateError != "" {
				return
			}

			configured, err := server.ConfigureProvider(ctx, &tfprotov6.ConfigureProviderRequest{Config: &config})
			if err != nil {
				t.Fatal(err)
			}
			if got := diagnosticSummary(configured.Diagnostics, tfprotov6.DiagnosticSeverityError); got != tc.wantConfigureError {
				t.Fatalf("configure error = %q, want %q: %v", got, tc.wantConfigureError, configured.Diagnostics)
			}
			if got := diagnosticSummary(configured.Diagnostics, tfprotov6.DiagnosticSeverityWarning); got != tc.wantConfigureWarning {
				t.Fatalf("configure warning = %q, want %q: %v", got, tc.wantConfigureWarning, configured.Diagnostics)
			}
		})
	}
}

func diagnosticSummary(diagnostics []*tfprotov6.Diagnostic, severity tfprotov6.DiagnosticSeverity) string {
	for _, diagnostic := range diagnostics {
		if diagnostic.Severity == severity {
			return diagnostic.Summary
		}
	}
	return ""
}

func TestTeamLookupErrorDetail(t *testing.T) {
	notFound := client.APIError{Code: "not_found", Message: "Team not found", StatusCode: 404}
	forbidden := client.APIError{Code: "forbidden", Message: "Not authorized", StatusCode: 403}
	for _, tc := range []struct {
		name    string
		err     error
		useOIDC bool
		want    string
	}{
		{
			name: "API token, not found",
			err:  notFound,
			want: "You provided a `team` field on the Vercel provider, but the team could not be found. Please check the team slug or ID is correct and that your api_token has access to the team.",
		},
		{
			name: "API token, unexpected error",
			err:  errors.New("boom"),
			want: "Could not read Vercel Team my-team, unexpected error: boom",
		},
		{
			name:    "OIDC, not found",
			err:     notFound,
			useOIDC: true,
			want:    "Could not read Vercel Team my-team: not_found - Team not found. Please check that the permissions of the OIDC federation policy include read:team.",
		},
		{
			name:    "OIDC, forbidden",
			err:     forbidden,
			useOIDC: true,
			want:    "Could not read Vercel Team my-team: forbidden - Not authorized. Please check that the permissions of the OIDC federation policy include read:team.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := teamLookupErrorDetail("my-team", tc.err, tc.useOIDC)
			if got != tc.want {
				t.Fatalf("detail = %q, want %q", got, tc.want)
			}
		})
	}
}
