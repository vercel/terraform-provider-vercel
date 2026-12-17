package vercel

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The Vercel API can hide drain delivery secrets (header values, the signing
// secret and the endpoint's credentials, path and query) in its responses.
// These helpers detect those masked values so the known values from prior
// state or plan are kept instead, avoiding perpetual drift.

const drainRedactedValue = "<redacted>"

var drainAuthSchemes = []string{"Bearer ", "Basic ", "Splunk "}

func containsDrainRedaction(value string) bool {
	lower := strings.ToLower(value)
	return strings.Contains(lower, "<redacted>") || strings.Contains(lower, "%3credacted%3e")
}

// maskDrainHeaderValue mirrors the API's masking of a header value.
func maskDrainHeaderValue(value string) string {
	prefix := ""
	for _, scheme := range drainAuthSchemes {
		if len(value) > len(scheme) && strings.EqualFold(value[:len(scheme)], scheme) {
			prefix = value[:len(scheme)]
			value = value[len(scheme):]
			break
		}
	}
	if len(value) > 10 {
		return prefix + strings.Repeat("*", len(value)-4) + value[len(value)-4:]
	}
	return prefix + drainRedactedValue
}

func isMaskedDrainHeaderValue(apiValue, priorValue string) bool {
	return containsDrainRedaction(apiValue) || apiValue == maskDrainHeaderValue(priorValue)
}

// drainHeadersFromAPI replaces masked header values returned by the API with
// the matching values from prior. Header names are matched case-insensitively.
func drainHeadersFromAPI(ctx context.Context, apiHeaders map[string]string, prior types.Map) (map[string]string, diag.Diagnostics) {
	if prior.IsNull() || prior.IsUnknown() || len(apiHeaders) == 0 {
		return apiHeaders, nil
	}

	var priorHeaders map[string]string
	diags := prior.ElementsAs(ctx, &priorHeaders, false)
	if diags.HasError() {
		return nil, diags
	}

	result := make(map[string]string, len(apiHeaders))
	for name, value := range apiHeaders {
		priorName, priorValue, ok := lookupDrainHeader(priorHeaders, name)
		if ok && isMaskedDrainHeaderValue(value, priorValue) {
			result[priorName] = priorValue
			continue
		}
		result[name] = value
	}
	return result, nil
}

func lookupDrainHeader(headers map[string]string, name string) (string, string, bool) {
	if value, ok := headers[name]; ok {
		return name, value, true
	}
	for priorName, value := range headers {
		if strings.EqualFold(priorName, name) {
			return priorName, value, true
		}
	}
	return "", "", false
}

// drainEndpointFromAPI keeps the prior endpoint when the API masks it.
func drainEndpointFromAPI(apiEndpoint string, prior types.String) types.String {
	if containsDrainRedaction(apiEndpoint) && !prior.IsNull() && !prior.IsUnknown() {
		return prior
	}
	return types.StringValue(apiEndpoint)
}

func isMaskedDrainSecret(secret string) bool {
	return strings.EqualFold(secret, drainRedactedValue)
}

// drainSecretFromAPI keeps a known prior secret, and only takes the API value
// when there is no prior value or the prior value is itself masked (e.g. after
// an import while secrets were hidden).
func drainSecretFromAPI(apiSecret string, prior types.String) types.String {
	if prior.IsNull() || prior.IsUnknown() {
		return types.StringValue(apiSecret)
	}
	if isMaskedDrainSecret(prior.ValueString()) && apiSecret != "" && !isMaskedDrainSecret(apiSecret) {
		return types.StringValue(apiSecret)
	}
	return prior
}
