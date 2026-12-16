package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// Domain is the information Vercel exposes about an apex domain that has been added to an
// account or team. It is distinct from a ProjectDomain, which associates a domain name with
// a specific project.
type Domain struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	TeamID              string   `json:"-"`
	Nameservers         []string `json:"nameservers"`
	IntendedNameservers []string `json:"intendedNameservers"`
	CustomNameservers   []string `json:"customNameservers"`
	Zone                bool     `json:"zone"`
	CreatedAt           *int64   `json:"createdAt"`
	ExpiresAt           *int64   `json:"expiresAt"`
	BoughtAt            *int64   `json:"boughtAt"`
}

// domainResponse unwraps the { "domain": {...} } envelope used by the create and read endpoints.
type domainResponse struct {
	Domain Domain `json:"domain"`
}

func (c *Client) domainURL(path, teamID string) string {
	u := c.baseURL + path
	if teamID = c.TeamID(teamID); teamID != "" {
		u += "?teamId=" + url.QueryEscape(teamID)
	}
	return u
}

// CreateDomain connects an existing apex domain without registering or transferring it.
func (c *Client) CreateDomain(ctx context.Context, name, teamID string, zone *bool) (Domain, error) {
	// The add endpoint can change an existing domain's DNS zone. Require an
	// explicit import before Terraform takes over a domain already on this team.
	_, err := c.GetDomain(ctx, name, teamID)
	if err == nil {
		return Domain{}, fmt.Errorf("domain %q already exists on this account; import it before managing it with Terraform", name)
	}
	if !NotFound(err) {
		return Domain{}, fmt.Errorf("checking for existing domain %q: %w", name, err)
	}

	body := map[string]any{"method": "add", "name": name}
	if zone != nil {
		body["zone"] = *zone
	}
	var response domainResponse
	err = c.doRequest(clientRequest{
		ctx: ctx, method: http.MethodPost, url: c.domainURL("/v7/domains", teamID),
		body: string(mustMarshal(body)),
	}, &response)
	response.Domain.TeamID = c.TeamID(teamID)
	return response.Domain, err
}

// GetDomain looks up an account or team domain by name.
func (c *Client) GetDomain(ctx context.Context, name, teamID string) (Domain, error) {
	var response domainResponse
	err := c.doRequest(clientRequest{
		ctx: ctx, method: http.MethodGet, url: c.domainURL("/v5/domains/"+url.PathEscape(name), teamID),
	}, &response)
	if err != nil {
		return Domain{}, err
	}
	// A subdomain lookup can return a parent owned by the same team.
	if response.Domain.Name != name {
		return Domain{}, fmt.Errorf("requested domain %q but Vercel returned %q", name, response.Domain.Name)
	}
	response.Domain.TeamID = c.TeamID(teamID)
	return response.Domain, nil
}

// UpdateDomainZone changes only the Vercel DNS zone setting.
func (c *Client) UpdateDomainZone(ctx context.Context, name, teamID string, zone bool) (Domain, error) {
	err := c.doRequest(clientRequest{
		ctx: ctx, method: http.MethodPatch, url: c.domainURL("/v3/domains/"+url.PathEscape(name), teamID),
		body: string(mustMarshal(map[string]any{"op": "update", "zone": zone})),
	}, nil)
	if err != nil {
		return Domain{}, err
	}
	// PATCH returns settings only.
	return c.GetDomain(ctx, name, teamID)
}

// DeleteDomain removes a domain only after its project mappings have been detached.
func (c *Client) DeleteDomain(ctx context.Context, name, teamID string) error {
	// DELETE cascades to project domains, including ones outside this state.
	var result struct {
		ProjectDomains []struct {
			Name string `json:"name"`
		} `json:"projectDomains"`
	}
	u := c.domainURL("/v1/domains/"+url.PathEscape(name)+"/project-domains", teamID)
	err := c.doRequest(clientRequest{ctx: ctx, method: http.MethodGet, url: u}, &result)
	if err != nil {
		if NotFound(err) {
			// A missing project-domains endpoint does not prove the domain is gone.
			if _, readErr := c.GetDomain(ctx, name, teamID); NotFound(readErr) {
				return nil
			}
		}
		return fmt.Errorf("checking project domains for %q: %w", name, err)
	}
	if result.ProjectDomains == nil {
		return fmt.Errorf("the API did not return project domains for %q", name)
	}
	if len(result.ProjectDomains) > 0 {
		return fmt.Errorf("domain %q is in use by project domain %q; remove all project domains before deleting it", name, result.ProjectDomains[0].Name)
	}

	err = c.doRequest(clientRequest{
		ctx: ctx, method: http.MethodDelete, url: c.domainURL("/v6/domains/"+url.PathEscape(name), teamID),
	}, nil)
	if NotFound(err) {
		return nil
	}
	return err
}
