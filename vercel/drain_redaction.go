package vercel

import (
	"context"
	"net/url"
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
		if len(value) > len(scheme) && strings.HasPrefix(value, scheme) {
			prefix = scheme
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

// drainEndpointFromAPI keeps the prior endpoint when the API returns the masked
// form of it, so changes to the scheme, host, port or credentials still show up.
func drainEndpointFromAPI(apiEndpoint string, prior types.String) types.String {
	if containsDrainRedaction(apiEndpoint) && !prior.IsNull() && !prior.IsUnknown() &&
		maskedDrainEndpointsMatch(apiEndpoint, maskDrainEndpoint(prior.ValueString())) {
		return prior
	}
	return types.StringValue(apiEndpoint)
}

// URL schemes for which JavaScript's URL normalizes an empty path to "/".
var drainSpecialSchemes = map[string]bool{"http": true, "https": true, "ws": true, "wss": true, "ftp": true}

var drainDefaultPorts = map[string]string{"http": "80", "https": "443", "ws": "80", "wss": "443", "ftp": "21"}

// maskDrainEndpoint mirrors the API's masking of a drain endpoint.
func maskDrainEndpoint(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return drainRedactedValue
	}
	password, _ := u.User.Password()
	hasCredentials := u.User.Username() != "" || password != ""
	path := u.EscapedPath()
	if path == "" && drainSpecialSchemes[u.Scheme] {
		path = "/"
	}
	hasPath := path != "/" || u.RawQuery != "" || u.Fragment != ""
	if !hasCredentials && !hasPath {
		return endpoint
	}
	credentials := ""
	if hasCredentials {
		credentials = drainRedactedValue + "@"
	}
	suffix := ""
	if hasPath {
		suffix = drainRedactedValue
	}
	return u.Scheme + "://" + credentials + u.Host + "/" + suffix
}

type maskedDrainEndpoint struct {
	scheme         string
	host           string
	hasCredentials bool
	hasPath        bool
}

// parseMaskedDrainEndpoint splits a masked endpoint by hand, since url.Parse
// rejects "<redacted>" in the userinfo.
func parseMaskedDrainEndpoint(endpoint string) (maskedDrainEndpoint, bool) {
	scheme, rest, ok := strings.Cut(endpoint, "://")
	if !ok || scheme == "" {
		return maskedDrainEndpoint{}, false
	}
	scheme = strings.ToLower(scheme)
	authority, tail := rest, ""
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		authority, tail = rest[:i], rest[i:]
	}
	result := maskedDrainEndpoint{scheme: scheme, hasPath: tail != "" && tail != "/"}
	if i := strings.LastIndex(authority, "@"); i >= 0 {
		result.hasCredentials = true
		authority = authority[i+1:]
	}
	host := strings.ToLower(authority)
	if port, ok := drainDefaultPorts[scheme]; ok {
		host = strings.TrimSuffix(host, ":"+port)
	}
	if host == "" {
		return maskedDrainEndpoint{}, false
	}
	result.host = host
	return result, true
}

func maskedDrainEndpointsMatch(a, b string) bool {
	parsedA, okA := parseMaskedDrainEndpoint(a)
	parsedB, okB := parseMaskedDrainEndpoint(b)
	if !okA || !okB {
		return !okA && !okB && strings.EqualFold(a, b)
	}
	return parsedA == parsedB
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
