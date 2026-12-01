package client

import (
	"context"
	"fmt"
	"net/url"
)

// SetProjectWebAnalytics enables or disables Web Analytics for a project.
func (c *Client) SetProjectWebAnalytics(ctx context.Context, projectID, teamID string, enabled bool) error {
	query := url.Values{"projectId": {projectID}}
	if teamID = c.TeamID(teamID); teamID != "" {
		query.Set("teamId", teamID)
	}
	endpoint := urlWithQuery(c.baseURL+"/web/insights/toggle", query)
	payload := struct {
		Value bool `json:"value"`
	}{Value: enabled}
	var response struct {
		Value *bool `json:"value"`
	}
	if err := c.doRequest(clientRequest{ctx: ctx, method: "POST", url: endpoint, body: string(mustMarshal(payload))}, &response); err != nil {
		return err
	}
	if response.Value == nil || *response.Value != enabled {
		return fmt.Errorf("unexpected Web Analytics status for project %s: expected %t", projectID, enabled)
	}
	return nil
}
