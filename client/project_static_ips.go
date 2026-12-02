package client

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

const sharedNetworkIDPrefix = "sn-"

// ProjectConnectConfiguration is a link between a project environment and a network.
type ProjectConnectConfiguration struct {
	ConnectConfigurationID string  `json:"connectConfigurationId"`
	Region                 *string `json:"dc"`
	EnvID                  string  `json:"envId"`
	Passive                bool    `json:"passive"`
	BuildsEnabled          bool    `json:"buildsEnabled"`
}

// ProjectStaticIPs is the Static IPs configuration of a project.
type ProjectStaticIPs struct {
	TeamID    string
	ProjectID string
	// Enabled is the project's Static IPs opt-in, which bills the project.
	Enabled bool
	Builds  bool
	Regions []string
	// IPAddresses maps each active region to its egress IP addresses.
	IPAddresses map[string][]string
}

type projectStaticIPsResponse struct {
	StaticIPs *struct {
		Enabled bool `json:"enabled"`
	} `json:"staticIps"`
	ConnectConfigurations []ProjectConnectConfiguration `json:"connectConfigurations"`
}

// UpdateProjectStaticIPsRequest configures the regions and builds of a project's Static IPs.
// Nil fields are left unchanged.
type UpdateProjectStaticIPsRequest struct {
	TeamID    string    `json:"-"`
	ProjectID string    `json:"-"`
	Regions   *[]string `json:"regions,omitempty"`
	Builds    *bool     `json:"builds,omitempty"`
}

func (c *Client) projectURL(projectID, teamID, suffix string) string {
	query := url.Values{}
	if resolvedTeamID := c.TeamID(teamID); resolvedTeamID != "" {
		query.Set("teamId", resolvedTeamID)
	}
	return urlWithQuery(fmt.Sprintf("%s/v9/projects/%s%s", c.baseURL, url.PathEscape(projectID), suffix), query)
}

// GetProjectStaticIPs returns a project's Static IPs configuration and the egress IPs of each region.
func (c *Client) GetProjectStaticIPs(ctx context.Context, projectID, teamID string) (ProjectStaticIPs, error) {
	requestURL := c.projectURL(projectID, teamID, "")
	tflog.Info(ctx, "reading project static ips", map[string]any{"url": requestURL})

	var response projectStaticIPsResponse
	err := c.doRequest(clientRequest{
		ctx:    ctx,
		method: "GET",
		url:    requestURL,
	}, &response)
	if err != nil {
		return ProjectStaticIPs{}, err
	}

	out, err := c.projectStaticIPsFromLinks(ctx, projectID, teamID, response.ConnectConfigurations)
	if err != nil {
		return ProjectStaticIPs{}, err
	}
	out.Enabled = response.StaticIPs != nil && response.StaticIPs.Enabled
	return out, nil
}

// SetProjectStaticIPsEnabled opts a project in or out of Static IPs.
func (c *Client) SetProjectStaticIPsEnabled(ctx context.Context, projectID, teamID string, enabled bool) error {
	requestURL := c.projectURL(projectID, teamID, "")
	tflog.Info(ctx, "updating project static ips opt-in", map[string]any{"url": requestURL, "enabled": enabled})

	type staticIPs struct {
		Enabled bool `json:"enabled"`
	}
	return c.doRequest(clientRequest{
		ctx:    ctx,
		method: "PATCH",
		url:    requestURL,
		body: string(mustMarshal(struct {
			StaticIPs staticIPs `json:"staticIps"`
		}{staticIPs{Enabled: enabled}})),
		sensitiveResponse: true,
	}, nil)
}

// UpdateProjectStaticIPs sets the regions and builds of a project's Static IPs and returns the
// resulting configuration. Enabled is not part of the response and is reported as false.
func (c *Client) UpdateProjectStaticIPs(ctx context.Context, request UpdateProjectStaticIPsRequest) (ProjectStaticIPs, error) {
	requestURL := c.projectURL(request.ProjectID, request.TeamID, "/shared-connect-links")
	body := string(mustMarshal(request))
	tflog.Info(ctx, "updating project static ips", map[string]any{"url": requestURL, "body": body})

	var links []ProjectConnectConfiguration
	err := c.doRequest(clientRequest{
		ctx:    ctx,
		method: "PATCH",
		url:    requestURL,
		body:   body,
	}, &links)
	if err != nil {
		return ProjectStaticIPs{}, err
	}
	return c.projectStaticIPsFromLinks(ctx, request.ProjectID, request.TeamID, links)
}

// projectStaticIPsFromLinks keeps the active links to shared networks and reads each network
// once for its region and egress IPs. Passive links are being torn down and are ignored.
func (c *Client) projectStaticIPsFromLinks(ctx context.Context, projectID, teamID string, links []ProjectConnectConfiguration) (ProjectStaticIPs, error) {
	out := ProjectStaticIPs{
		TeamID:      c.TeamID(teamID),
		ProjectID:   projectID,
		Regions:     []string{},
		IPAddresses: map[string][]string{},
	}

	networks := map[string]*string{}
	for _, link := range links {
		if link.Passive || !strings.HasPrefix(link.ConnectConfigurationID, sharedNetworkIDPrefix) {
			continue
		}
		if link.BuildsEnabled {
			out.Builds = true
		}
		if region, ok := networks[link.ConnectConfigurationID]; !ok || region == nil {
			networks[link.ConnectConfigurationID] = link.Region
		}
	}

	networkIDs := make([]string, 0, len(networks))
	for id := range networks {
		networkIDs = append(networkIDs, id)
	}
	sort.Strings(networkIDs)

	for _, id := range networkIDs {
		network, err := c.ReadNetwork(ctx, ReadNetworkRequest{NetworkID: id, TeamID: teamID})
		if err != nil {
			return ProjectStaticIPs{}, fmt.Errorf("unable to read the egress IPs of network %s: %w", id, err)
		}
		region := network.Region
		if linkRegion := networks[id]; linkRegion != nil && *linkRegion != "" {
			region = *linkRegion
		}
		if region == "" {
			return ProjectStaticIPs{}, fmt.Errorf("unable to determine the region of network %s", id)
		}
		ips := []string{}
		if network.EgressIPAddresses != nil {
			ips = append(ips, *network.EgressIPAddresses...)
		}
		sort.Strings(ips)
		if _, ok := out.IPAddresses[region]; !ok {
			out.Regions = append(out.Regions, region)
		}
		out.IPAddresses[region] = append(out.IPAddresses[region], ips...)
	}
	sort.Strings(out.Regions)
	return out, nil
}
