package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

type MarketplaceIntegration struct {
	ID                               string `json:"id"`
	Slug                             string `json:"slug"`
	Name                             string `json:"name"`
	IsMarketplace                    bool   `json:"isMarketplace"`
	IsExternal                       bool   `json:"isExternal"`
	PrivacyURL                       string `json:"privacyDocUri"`
	EULAURL                          string `json:"eulaDocUri"`
	SupportsInstallationBillingPlans bool   `json:"supportsInstallationBillingPlans"`
	Capabilities                     struct {
		RequiresBrowserInstall bool `json:"requiresBrowserInstall"`
	} `json:"capabilities"`
}

type MarketplaceInstallation struct {
	ID                string `json:"id"`
	IntegrationID     string `json:"integrationId"`
	Slug              string `json:"slug"`
	InstallationType  string `json:"installationType"`
	ProjectSelection  string `json:"projectSelection"`
	CompletedAt       int64  `json:"completedAt"`
	DeleteRequestedAt *int64 `json:"deleteRequestedAt"`
	DisabledAt        *int64 `json:"disabledAt"`
}

func (i MarketplaceInstallation) Active() bool {
	return i.CompletedAt != 0 && i.DeleteRequestedAt == nil && i.DisabledAt == nil
}

type MarketplaceProduct struct {
	ID             string          `json:"id"`
	Slug           string          `json:"slug"`
	Name           string          `json:"name"`
	MetadataSchema json.RawMessage `json:"metadataSchema"`
}

type MarketplacePlan struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Disabled bool   `json:"disabled"`
}

type MarketplaceResource struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Product struct {
		ID             string `json:"id"`
		Slug           string `json:"slug"`
		InstallationID string `json:"integrationConfigurationId"`
	} `json:"product"`
}

type MarketplaceProjectConnection struct {
	ID           string   `json:"id"`
	ProjectID    string   `json:"projectId"`
	Environments []string `json:"envVarEnvironments"`
}

func (c *Client) marketplaceRequest(ctx context.Context, method, path, team string, query url.Values, body, out any) error {
	if query == nil {
		query = url.Values{}
	}
	if team = c.TeamID(team); team != "" {
		query.Set("teamId", team)
	}
	req := clientRequest{ctx: ctx, method: method, url: urlWithQuery(c.baseURL+path, query), sensitiveResponse: true}
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode Marketplace request: %w", err)
		}
		req.body = string(b)
	}
	return c.doRequest(req, out)
}

func (c *Client) GetMarketplaceIntegration(ctx context.Context, key, team string) (v MarketplaceIntegration, err error) {
	err = c.marketplaceRequest(ctx, http.MethodGet, "/v2/integrations/integration/"+url.PathEscape(key), team, nil, nil, &v)
	return
}

func (c *Client) ListMarketplaceInstallations(ctx context.Context, key, team string) (v []MarketplaceInstallation, err error) {
	err = c.marketplaceRequest(ctx, http.MethodGet, "/v1/integrations/configurations", team, url.Values{"view": {"project"}, "integrationIdOrSlug": {key}, "skipBillingData": {"true"}}, nil, &v)
	return
}

func (c *Client) GetMarketplaceInstallation(ctx context.Context, id, team string) (v MarketplaceInstallation, err error) {
	err = c.marketplaceRequest(ctx, http.MethodGet, "/v1/integrations/configuration/"+url.PathEscape(id), team, nil, nil, &v)
	return
}

func (c *Client) InstallMarketplaceIntegration(ctx context.Context, id, team string, policies map[string]string) (v MarketplaceInstallation, err error) {
	err = c.marketplaceRequest(ctx, http.MethodPost, "/v2/integrations/integration/"+url.PathEscape(id)+"/marketplace/install", team, nil, map[string]any{"source": "marketplace", "acceptedPolicies": policies}, &v)
	return
}

func (c *Client) UninstallMarketplaceIntegration(ctx context.Context, id, team string) error {
	return c.marketplaceRequest(ctx, http.MethodPost, "/v2/integrations/installations/"+url.PathEscape(id)+"/uninstall", team, nil, nil, nil)
}

func (c *Client) ListMarketplaceProducts(ctx context.Context, installationID, team string) ([]MarketplaceProduct, error) {
	var v struct {
		Products []MarketplaceProduct `json:"products"`
	}
	err := c.marketplaceRequest(ctx, http.MethodGet, "/v1/integrations/configuration/"+url.PathEscape(installationID)+"/products", team, nil, nil, &v)
	return v.Products, err
}

func (c *Client) ListMarketplacePlans(ctx context.Context, integrationID, installationID, productID, team, metadata string) ([]MarketplacePlan, error) {
	q := url.Values{"integrationConfigurationId": {installationID}}
	if metadata != "" {
		q.Set("metadata", metadata)
	}
	var v struct {
		Plans []MarketplacePlan `json:"plans"`
	}
	err := c.marketplaceRequest(ctx, http.MethodGet, "/v1/integrations/integration/"+url.PathEscape(integrationID)+"/products/"+url.PathEscape(productID)+"/plans", team, q, nil, &v)
	return v.Plans, err
}

func (c *Client) GetMarketplaceResource(ctx context.Context, id, team string) (MarketplaceResource, error) {
	var v struct {
		Store MarketplaceResource `json:"store"`
	}
	err := c.marketplaceRequest(ctx, http.MethodGet, "/v1/storage/stores/"+url.PathEscape(id), team, url.Values{"skip-metadata": {"true"}}, nil, &v)
	if err == nil && v.Store.Type != "integration" {
		return MarketplaceResource{}, fmt.Errorf("resource %s is not a Marketplace resource", id)
	}
	return v.Store, err
}

func (c *Client) ListMarketplaceResources(ctx context.Context, installationID, team string) ([]MarketplaceResource, error) {
	var v struct {
		Stores []MarketplaceResource `json:"stores"`
	}
	err := c.marketplaceRequest(ctx, http.MethodGet, "/v1/storage/stores", team, url.Values{"integrationConfigurationId": {installationID}, "skip-metadata": {"true"}}, nil, &v)
	return v.Stores, err
}

func marketplaceResourceConnectionsPath(id string) string {
	return "/v1/storage/stores/" + url.PathEscape(id) + "/connections"
}

func (c *Client) ListMarketplaceProjectConnections(ctx context.Context, id, team string) ([]MarketplaceProjectConnection, error) {
	var v struct {
		Connections []MarketplaceProjectConnection `json:"connections"`
	}
	err := c.marketplaceRequest(ctx, http.MethodGet, marketplaceResourceConnectionsPath(id), team, nil, nil, &v)
	return v.Connections, err
}

func (c *Client) ConnectMarketplaceResource(ctx context.Context, store MarketplaceResource, team, project string, environments []string) error {
	path := "/v1/integrations/installations/" + url.PathEscape(store.Product.InstallationID) + "/resources/" + url.PathEscape(store.ID) + "/connections"
	return c.marketplaceRequest(ctx, http.MethodPost, path, team, nil, map[string]any{"projectId": project, "envVarEnvironments": environments}, nil)
}

func (c *Client) UpdateMarketplaceProjectConnection(ctx context.Context, id, connection, team string, environments []string) (v MarketplaceProjectConnection, err error) {
	err = c.marketplaceRequest(ctx, http.MethodPatch, marketplaceResourceConnectionsPath(id)+"/"+url.PathEscape(connection), team, nil, map[string]any{"envVarEnvironments": environments}, &v)
	return
}

func (c *Client) DisconnectMarketplaceResource(ctx context.Context, id, connection, team string) error {
	return c.marketplaceRequest(ctx, http.MethodDelete, marketplaceResourceConnectionsPath(id)+"/"+url.PathEscape(connection), team, nil, nil, nil)
}
