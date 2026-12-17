package vercel

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

func TestMaskDrainHeaderValue(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		value string
		want  string
	}{
		{value: "short", want: "<redacted>"},
		{value: "0123456789", want: "<redacted>"},
		{value: "01234567890abcd", want: "***********abcd"},
		{value: "Bearer 0123456789abcd", want: "Bearer **********abcd"},
		{value: "Bearer short", want: "Bearer <redacted>"},
		{value: "bearer 0123456789abcd", want: "*****************abcd"},
		{value: "Basic dXNlcjpwYXNzd29yZA==", want: "Basic ****************ZA=="},
		{value: "Splunk 12345678-abcd-efgh", want: "Splunk **************efgh"},
	} {
		if got := maskDrainHeaderValue(tc.value); got != tc.want {
			t.Errorf("maskDrainHeaderValue(%q) = %q, want %q", tc.value, got, tc.want)
		}
	}
}

func TestDrainHeadersFromAPI(t *testing.T) {
	t.Parallel()

	prior := types.MapValueMust(types.StringType, map[string]attr.Value{
		"Authorization": types.StringValue("Bearer 0123456789abcd"),
		"X-Api-Key":     types.StringValue("01234567890abcd"),
		"X-Short":       types.StringValue("short"),
		"X-Encoded":     types.StringValue("encoded-value"),
		"X-Changed":     types.StringValue("old-value-that-is-long"),
		"X-Lower":       types.StringValue("bearer 0123456789abcd"),
	})

	got, diags := drainHeadersFromAPI(context.Background(), map[string]string{
		"authorization": "Bearer **********abcd",
		"X-Api-Key":     "***********abcd",
		"X-Short":       "<REDACTED>",
		"X-Encoded":     "%3Credacted%3E",
		"X-Changed":     "new-plaintext-value",
		"X-Unknown":     "<redacted>",
		"X-Lower":       "*****************abcd",
	}, prior)
	if diags.HasError() {
		t.Fatal(diags)
	}

	want := map[string]string{
		"Authorization": "Bearer 0123456789abcd",
		"X-Api-Key":     "01234567890abcd",
		"X-Short":       "short",
		"X-Encoded":     "encoded-value",
		"X-Changed":     "new-plaintext-value",
		"X-Unknown":     "<redacted>",
		"X-Lower":       "bearer 0123456789abcd",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("drainHeadersFromAPI() = %v, want %v", got, want)
	}
}

func TestDrainHeadersFromAPIWithoutPriorKeepsMaskedValues(t *testing.T) {
	t.Parallel()

	apiHeaders := map[string]string{"Authorization": "Bearer **********abcd"}
	got, diags := drainHeadersFromAPI(context.Background(), apiHeaders, types.MapNull(types.StringType))
	if diags.HasError() {
		t.Fatal(diags)
	}
	if !reflect.DeepEqual(got, apiHeaders) {
		t.Fatalf("drainHeadersFromAPI() = %v, want %v", got, apiHeaders)
	}
}

func TestMaskDrainEndpoint(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		endpoint string
		want     string
	}{
		{endpoint: "https://example.com", want: "https://example.com"},
		{endpoint: "https://example.com/", want: "https://example.com/"},
		{endpoint: "https://example.com/logs", want: "https://example.com/<redacted>"},
		{endpoint: "https://example.com?token=abc", want: "https://example.com/<redacted>"},
		{endpoint: "https://user:pass@example.com", want: "https://<redacted>@example.com/"},
		{endpoint: "https://user:pass@example.com:8443/logs", want: "https://<redacted>@example.com:8443/<redacted>"},
		{endpoint: "s3://bucket", want: "s3://bucket/<redacted>"},
		{endpoint: "not a url", want: "<redacted>"},
	} {
		if got := maskDrainEndpoint(tc.endpoint); got != tc.want {
			t.Errorf("maskDrainEndpoint(%q) = %q, want %q", tc.endpoint, got, tc.want)
		}
	}
}

func TestDrainEndpointFromAPI(t *testing.T) {
	t.Parallel()

	withCredentials := types.StringValue("https://user:pass@example.com/logs?token=abc")
	withoutCredentials := types.StringValue("https://example.com/logs")
	for _, tc := range []struct {
		name  string
		api   string
		prior types.String
		want  types.String
	}{
		{name: "same host and credentials", api: "https://<redacted>@example.com/<redacted>", prior: withCredentials, want: withCredentials},
		{name: "same host", api: "https://example.com/<redacted>", prior: withoutCredentials, want: withoutCredentials},
		{name: "url-encoded redaction", api: "https://example.com/%3Credacted%3E", prior: withoutCredentials, want: withoutCredentials},
		{name: "normalized host and default port", api: "HTTPS://Example.COM:443/<redacted>", prior: withoutCredentials, want: withoutCredentials},
		{name: "explicit default port in prior", api: "https://example.com/<redacted>", prior: types.StringValue("https://example.com:443/logs"), want: types.StringValue("https://example.com:443/logs")},
		{name: "different host", api: "https://other.example.com/<redacted>", prior: withoutCredentials, want: types.StringValue("https://other.example.com/<redacted>")},
		{name: "different port", api: "https://example.com:8443/<redacted>", prior: withoutCredentials, want: types.StringValue("https://example.com:8443/<redacted>")},
		{name: "different scheme", api: "http://example.com/<redacted>", prior: withoutCredentials, want: types.StringValue("http://example.com/<redacted>")},
		{name: "credentials added", api: "https://<redacted>@example.com/<redacted>", prior: withoutCredentials, want: types.StringValue("https://<redacted>@example.com/<redacted>")},
		{name: "credentials removed", api: "https://example.com/<redacted>", prior: withCredentials, want: types.StringValue("https://example.com/<redacted>")},
		{name: "path removed", api: "https://<redacted>@example.com/", prior: withCredentials, want: types.StringValue("https://<redacted>@example.com/")},
		{name: "same s3 bucket", api: "s3://bucket/<redacted>", prior: types.StringValue("s3://bucket/prefix"), want: types.StringValue("s3://bucket/prefix")},
		{name: "different s3 bucket", api: "s3://other/<redacted>", prior: types.StringValue("s3://bucket/prefix"), want: types.StringValue("s3://other/<redacted>")},
		{name: "no prior", api: "https://example.com/<redacted>", prior: types.StringNull(), want: types.StringValue("https://example.com/<redacted>")},
		{name: "not masked", api: "https://other.example.com/logs", prior: withCredentials, want: types.StringValue("https://other.example.com/logs")},
	} {
		if got := drainEndpointFromAPI(tc.api, tc.prior); !got.Equal(tc.want) {
			t.Errorf("%s: drainEndpointFromAPI(%q, %s) = %s, want %s", tc.name, tc.api, tc.prior, got, tc.want)
		}
	}
}

func TestDrainSecretFromAPI(t *testing.T) {
	t.Parallel()

	const known = "a-known-secret-that-is-at-least-thirty-two-characters"
	for _, tc := range []struct {
		name  string
		api   string
		prior types.String
		want  types.String
	}{
		{name: "masked keeps prior", api: "<redacted>", prior: types.StringValue(known), want: types.StringValue(known)},
		{name: "plaintext keeps prior", api: "other", prior: types.StringValue(known), want: types.StringValue(known)},
		{name: "no prior takes API", api: "generated", prior: types.StringUnknown(), want: types.StringValue("generated")},
		{name: "no prior keeps masked", api: "<redacted>", prior: types.StringNull(), want: types.StringValue("<redacted>")},
		{name: "masked prior takes plaintext", api: known, prior: types.StringValue("<redacted>"), want: types.StringValue(known)},
	} {
		if got := drainSecretFromAPI(tc.api, tc.prior); !got.Equal(tc.want) {
			t.Errorf("%s: drainSecretFromAPI() = %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestResponseToLogDrainKeepsPriorValuesWhenRedacted(t *testing.T) {
	t.Parallel()

	const secret = "a-known-secret-that-is-at-least-thirty-two-characters"
	out := logDrainResponse("<redacted>")
	out.Endpoint = "https://<redacted>@example.com/<redacted>"
	out.Headers = map[string]string{"authorization": "Bearer **********abcd"}

	priorHeaders := types.MapValueMust(types.StringType, map[string]attr.Value{
		"Authorization": types.StringValue("Bearer 0123456789abcd"),
	})
	priorEndpoint := types.StringValue("https://user:pass@example.com/logs")

	result, diags := responseToLogDrain(
		context.Background(),
		out,
		types.StringValue(secret),
		types.Int64Null(),
		false,
		types.ListNull(drainSamplingRuleAttrType),
		priorHeaders,
		priorEndpoint,
	)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if !result.Headers.Equal(priorHeaders) {
		t.Fatalf("Headers = %s, want %s", result.Headers, priorHeaders)
	}
	if !result.Endpoint.Equal(priorEndpoint) {
		t.Fatalf("Endpoint = %s, want %s", result.Endpoint, priorEndpoint)
	}
	if got := result.Secret.ValueString(); got != secret {
		t.Fatalf("Secret = %q, want prior secret", got)
	}
}

func TestTraceDrainReadKeepsPriorValuesWhenRedacted(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.URL.Path != "/v1/drains/drn_123" {
			t.Errorf("unexpected request: %s %s", req.Method, req.URL)
			http.NotFound(w, req)
			return
		}
		w.Header().Set("content-type", "application/json")
		fmt.Fprint(w, `{
			"id":"drn_123",
			"ownerId":"team_123",
			"name":"traces",
			"projectIds":[],
			"delivery":{"type":"otlphttp","endpoint":{"traces":"https://example.com/<redacted>"},"encoding":"proto","headers":{"X-Api-Key":"***********abcd"},"secret":"<redacted>"},
			"sampling":[]
		}`)
	}))
	defer server.Close()

	ctx := context.Background()
	providerResource := &traceDrainResource{client: client.New("test").WithBaseURL(server.URL)}
	var schemaResponse resource.SchemaResponse
	providerResource.Schema(ctx, resource.SchemaRequest{}, &schemaResponse)

	prior := TraceDrain{
		ID:             types.StringValue("drn_123"),
		TeamID:         types.StringValue("team_123"),
		Name:           types.StringValue("traces"),
		DeliveryFormat: types.StringValue("proto"),
		Headers: types.MapValueMust(types.StringType, map[string]attr.Value{
			"X-Api-Key": types.StringValue("01234567890abcd"),
		}),
		ProjectIDs:    types.SetValueMust(types.StringType, []attr.Value{}),
		SamplingRules: types.ListNull(drainSamplingRuleAttrType),
		Secret:        types.StringValue("a-known-secret-that-is-at-least-thirty-two-characters"),
		Endpoint:      types.StringValue("https://example.com/v1/traces"),
	}
	state := tfsdk.State{Schema: schemaResponse.Schema}
	if diags := state.Set(ctx, prior); diags.HasError() {
		t.Fatal(diags)
	}

	readResponse := resource.ReadResponse{State: state}
	providerResource.Read(ctx, resource.ReadRequest{State: state}, &readResponse)
	if readResponse.Diagnostics.HasError() {
		t.Fatal(readResponse.Diagnostics)
	}

	var got TraceDrain
	if diags := readResponse.State.Get(ctx, &got); diags.HasError() {
		t.Fatal(diags)
	}
	if !got.Headers.Equal(prior.Headers) {
		t.Fatalf("Headers = %s, want %s", got.Headers, prior.Headers)
	}
	if !got.Endpoint.Equal(prior.Endpoint) {
		t.Fatalf("Endpoint = %s, want %s", got.Endpoint, prior.Endpoint)
	}
	if !got.Secret.Equal(prior.Secret) {
		t.Fatal("Secret was overwritten by the redacted API value")
	}
}

func TestAuditLogDrainFromAPIKeepsPriorValuesWhenRedacted(t *testing.T) {
	t.Parallel()

	redactedSecret := "<redacted>"
	prior := AuditLogDrain{
		HTTP: &AuditLogDrainHTTPConfig{
			Endpoint: types.StringValue("https://example.com/audit?token=abc"),
			Headers: types.MapValueMust(types.StringType, map[string]attr.Value{
				"Authorization": types.StringValue("Splunk 12345678-abcd-efgh"),
			}),
			Secret:      types.StringValue("a_very_long_and_very_well_specified_secret"),
			Compression: types.StringValue("gzip"),
		},
	}
	out := client.AuditLogDrain{
		ID:     "drn_123",
		TeamID: "team_123",
		Name:   "security",
		HTTP: &client.AuditLogDrainHTTPDelivery{
			Endpoint: "https://example.com/<redacted>",
			Encoding: "json",
			Headers:  map[string]string{"Authorization": "Splunk **************efgh"},
			Secret:   &redactedSecret,
		},
	}

	result, err := auditLogDrainFromAPI(context.Background(), out, &prior)
	if err != nil {
		t.Fatalf("auditLogDrainFromAPI() error = %v", err)
	}
	if !result.HTTP.Endpoint.Equal(prior.HTTP.Endpoint) {
		t.Fatalf("Endpoint = %s, want %s", result.HTTP.Endpoint, prior.HTTP.Endpoint)
	}
	if !result.HTTP.Headers.Equal(prior.HTTP.Headers) {
		t.Fatalf("Headers = %s, want %s", result.HTTP.Headers, prior.HTTP.Headers)
	}
	if !result.HTTP.Secret.Equal(prior.HTTP.Secret) {
		t.Fatal("Secret was overwritten by the redacted API value")
	}
}
