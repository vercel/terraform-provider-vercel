package client

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// OAuthAppNotFound detects the error returned when an OAuth app does not
// exist. The API reports a missing app as a plain 404; older API versions
// reported it as HTTP 400 with code "invalid_client", so both are accepted.
func OAuthAppNotFound(err error) bool {
	var apiErr APIError
	return err != nil && errors.As(err, &apiErr) && (apiErr.StatusCode == 404 || apiErr.Code == "invalid_client")
}

// OAuthAppClientSecretMetadata contains the non-sensitive metadata the API
// exposes about an OAuth app's client secrets. The secret value itself is only
// ever returned once, by CreateOAuthAppSecret.
type OAuthAppClientSecretMetadata struct {
	ID            string `json:"id"`
	LastFourChars string `json:"lastFourChars"`
}

// OAuthApp represents a "Sign in with Vercel" OAuth application.
type OAuthApp struct {
	ClientID          string                         `json:"clientId"`
	TeamID            string                         `json:"teamId"`
	Name              string                         `json:"name"`
	Slug              string                         `json:"slug"`
	Description       string                         `json:"description"`
	HomePageURI       string                         `json:"homePageUri"`
	RedirectURIs      []string                       `json:"redirectUris"`
	Scopes            []string                       `json:"scopes"`
	PrivacyPolicyURL  string                         `json:"privacyPolicyUrl"`
	TermsOfServiceURL string                         `json:"termsOfServiceUrl"`
	CodeOfConductURL  string                         `json:"codeOfConductUrl"`
	ClientSecrets     []OAuthAppClientSecretMetadata `json:"clientSecrets"`
}

type CreateOAuthAppRequest struct {
	TeamID            string   `json:"-"`
	Name              string   `json:"name"`
	Slug              string   `json:"slug"`
	Description       string   `json:"description,omitempty"`
	HomePageURI       string   `json:"homePageUri,omitempty"`
	RedirectURIs      []string `json:"redirectUris,omitempty"`
	Scopes            []string `json:"scopes,omitempty"`
	PrivacyPolicyURL  string   `json:"privacyPolicyUrl,omitempty"`
	TermsOfServiceURL string   `json:"termsOfServiceUrl,omitempty"`
	CodeOfConductURL  string   `json:"codeOfConductUrl,omitempty"`
}

// UpdateOAuthAppRequest updates an OAuth app. Nullable URL fields are pointers
// WITHOUT omitempty: an explicit JSON null is how the API clears a previously
// set value, so unset (nil) pointers are serialized as null deliberately.
type UpdateOAuthAppRequest struct {
	TeamID            string   `json:"-"`
	ClientID          string   `json:"-"`
	Name              string   `json:"name"`
	Slug              string   `json:"slug"`
	Description       string   `json:"description"`
	HomePageURI       *string  `json:"homePageUri"`
	RedirectURIs      []string `json:"redirectUris"`
	Scopes            []string `json:"scopes"`
	PrivacyPolicyURL  *string  `json:"privacyPolicyUrl"`
	TermsOfServiceURL *string  `json:"termsOfServiceUrl"`
	CodeOfConductURL  *string  `json:"codeOfConductUrl"`
}

// OAuthAppSecret is the response of generating a client secret. This is the
// ONLY time the API returns the plaintext secret; subsequent reads expose just
// its id and last four characters.
type OAuthAppSecret struct {
	ID            string `json:"id"`
	ClientID      string `json:"clientId"`
	ClientSecret  string `json:"clientSecret"`
	LastFourChars string `json:"lastFourChars"`
}

func (c *Client) appsURL(teamID string, segments ...string) string {
	endpoint := fmt.Sprintf("%s/v1/apps", c.baseURL)
	for _, segment := range segments {
		endpoint = fmt.Sprintf("%s/%s", endpoint, url.PathEscape(segment))
	}
	if id := c.TeamID(teamID); id != "" {
		endpoint = fmt.Sprintf("%s?%s", endpoint, url.Values{"teamId": []string{id}}.Encode())
	}
	return endpoint
}

func (c *Client) CreateOAuthApp(ctx context.Context, request CreateOAuthAppRequest) (a OAuthApp, err error) {
	url := c.appsURL(request.TeamID)
	payload := string(mustMarshal(request))
	tflog.Info(ctx, "creating oauth app", map[string]any{
		"url":     url,
		"payload": payload,
	})
	err = c.doRequest(clientRequest{
		ctx:    ctx,
		method: "POST",
		url:    url,
		body:   payload,
	}, &a)
	return a, err
}

func (c *Client) GetOAuthApp(ctx context.Context, clientID, teamID string) (OAuthApp, error) {
	url := c.appsURL(teamID, clientID)
	tflog.Info(ctx, "getting oauth app", map[string]any{
		"url": url,
	})
	var app OAuthApp
	if err := c.doRequest(clientRequest{
		ctx:    ctx,
		method: "GET",
		url:    url,
	}, &app); err != nil {
		return OAuthApp{}, err
	}
	// A token that cannot read the app gets a 200 with its public profile,
	// which omits every owner-only field.
	if app.ClientID == "" || app.TeamID == "" {
		return OAuthApp{}, APIError{
			Code:       "forbidden",
			Message:    fmt.Sprintf("The token does not have permission to read OAuth App %s.", clientID),
			StatusCode: 403,
		}
	}
	return app, nil
}

func (c *Client) UpdateOAuthApp(ctx context.Context, request UpdateOAuthAppRequest) (a OAuthApp, err error) {
	url := c.appsURL(request.TeamID, request.ClientID)
	payload := string(mustMarshal(request))
	tflog.Info(ctx, "updating oauth app", map[string]any{
		"url":     url,
		"payload": payload,
	})
	err = c.doRequest(clientRequest{
		ctx:    ctx,
		method: "PATCH",
		url:    url,
		body:   payload,
	}, &a)
	return a, err
}

func (c *Client) DeleteOAuthApp(ctx context.Context, clientID, teamID string) error {
	url := c.appsURL(teamID, clientID)
	tflog.Info(ctx, "deleting oauth app", map[string]any{
		"url": url,
	})
	return c.doRequest(clientRequest{
		ctx:    ctx,
		method: "DELETE",
		url:    url,
	}, nil)
}

func (c *Client) CreateOAuthAppSecret(ctx context.Context, clientID, teamID string) (s OAuthAppSecret, err error) {
	url := c.appsURL(teamID, clientID, "secrets")
	tflog.Info(ctx, "creating oauth app client secret", map[string]any{
		"url": url,
	})
	// The endpoint takes no parameters but rejects body-less requests with
	// 415 Unsupported Media Type — send an empty JSON object.
	err = c.doRequest(clientRequest{
		ctx:    ctx,
		method: "POST",
		url:    url,
		body:   "{}",
	}, &s)
	return s, err
}

func (c *Client) DeleteOAuthAppSecret(ctx context.Context, clientID, secretID, teamID string) error {
	url := c.appsURL(teamID, clientID, "secrets", secretID)
	tflog.Info(ctx, "deleting oauth app client secret", map[string]any{
		"url": url,
	})
	return c.doRequest(clientRequest{
		ctx:    ctx,
		method: "DELETE",
		url:    url,
	}, nil)
}
