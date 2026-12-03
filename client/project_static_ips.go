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

// ProjectStaticIPsNetworkNotFoundError identifies a missing linked network without
// treating the project's billed Static IPs configuration as deleted.
type ProjectStaticIPsNetworkNotFoundError struct {
	NetworkID string
}

func (e *ProjectStaticIPsNetworkNotFoundError) Error() string {
	return fmt.Sprintf("Static IPs network %s was not found", e.NetworkID)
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

func (c *Client) projectURL(version, projectID, teamID, suffix string) string {
	query := url.Values{}
	if resolvedTeamID := c.TeamID(teamID); resolvedTeamID != "" {
		query.Set("teamId", resolvedTeamID)
	}
	return urlWithQuery(fmt.Sprintf("%s/%s/projects/%s%s", c.baseURL, version, url.PathEscape(projectID), suffix), query)
}

// GetProjectStaticIPs returns a project's Static IPs configuration and the egress IPs of each region.
func (c *Client) GetProjectStaticIPs(ctx context.Context, projectID, teamID string) (ProjectStaticIPs, error) {
	requestURL := c.projectURL("v9", projectID, teamID, "")
	tflog.Info(ctx, "reading project static ips", map[string]any{"url": requestURL})

	var response projectStaticIPsResponse
	err := c.doRequest(clientRequest{
		ctx:               ctx,
		method:            "GET",
		url:               requestURL,
		sensitiveResponse: true,
	}, &response)
	if err != nil {
		return ProjectStaticIPs{}, err
	}

	out, err := c.projectStaticIPsFromLinks(ctx, projectID, teamID, response.ConnectConfigurations)
	out.Enabled = response.StaticIPs != nil && response.StaticIPs.Enabled
	return out, err
}

// SetProjectStaticIPsEnabled opts a project in or out of Static IPs.
func (c *Client) SetProjectStaticIPsEnabled(ctx context.Context, projectID, teamID string, enabled bool) error {
	requestURL := c.projectURL("v9", projectID, teamID, "")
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
	requestURL := c.projectURL("v1", request.ProjectID, request.TeamID, "/shared-connect-links")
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

// DisconnectProjectStaticIPs removes every region and turns builds off, without reading the networks.
func (c *Client) DisconnectProjectStaticIPs(ctx context.Context, projectID, teamID string) error {
	requestURL := c.projectURL("v1", projectID, teamID, "/shared-connect-links")
	regions := []string{}
	builds := false
	body := string(mustMarshal(UpdateProjectStaticIPsRequest{Regions: &regions, Builds: &builds}))
	tflog.Info(ctx, "disconnecting project static ips", map[string]any{"url": requestURL, "body": body})

	return c.doRequest(clientRequest{
		ctx:    ctx,
		method: "PATCH",
		url:    requestURL,
		body:   body,
	}, nil)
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

	linkRegions := map[string]string{}
	for _, link := range links {
		if link.Passive || !strings.HasPrefix(link.ConnectConfigurationID, sharedNetworkIDPrefix) {
			continue
		}
		out.Builds = out.Builds || link.BuildsEnabled
		if link.Region != nil && *link.Region != "" {
			linkRegions[link.ConnectConfigurationID] = *link.Region
		} else if _, ok := linkRegions[link.ConnectConfigurationID]; !ok {
			linkRegions[link.ConnectConfigurationID] = ""
		}
	}

	for id, region := range linkRegions {
		network, err := c.ReadNetwork(ctx, ReadNetworkRequest{NetworkID: id, TeamID: teamID})
		if NotFound(err) {
			return out, &ProjectStaticIPsNetworkNotFoundError{NetworkID: id}
		}
		if err != nil {
			return ProjectStaticIPs{}, fmt.Errorf("unable to read the egress IPs of network %s: %w", id, err)
		}
		if region == "" {
			region = network.Region
		}
		if region == "" {
			return ProjectStaticIPs{}, fmt.Errorf("unable to determine the region of network %s", id)
		}
		if _, ok := out.IPAddresses[region]; !ok {
			out.Regions = append(out.Regions, region)
			out.IPAddresses[region] = []string{}
		}
		if network.EgressIPAddresses != nil {
			out.IPAddresses[region] = append(out.IPAddresses[region], *network.EgressIPAddresses...)
		}
		sort.Strings(out.IPAddresses[region])
	}
	sort.Strings(out.Regions)
	return out, nil
}
