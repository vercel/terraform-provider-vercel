package client

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// CreateDeploymentRetentionRequest defines the information that needs to be passed to Vercel in order to
// create an deployment retention.
type DeploymentRetentionRequest struct {
	ExpirationPreview    string `json:"expiration,omitempty"`
	ExpirationProduction string `json:"expirationProduction,omitempty"`
	ExpirationCanceled   string `json:"expirationCanceled,omitempty"`
	ExpirationErrored    string `json:"expirationErrored,omitempty"`
}

// UpdateDeploymentRetentionRequest defines the information that needs to be passed to Vercel in order to
// update an deployment retention.
type UpdateDeploymentRetentionRequest struct {
	DeploymentRetention DeploymentRetentionRequest
	ProjectID           string
	TeamID              string
}

type DeploymentExpirationResponse struct {
	DeploymentExpiration
	TeamID string `json:"-"`
}

var DeploymentRetentionDaysToString = map[int]string{
	1:     "1d",
	7:     "1w",
	14:    "2w",
	30:    "1m",
	60:    "2m",
	90:    "3m",
	180:   "6m",
	365:   "1y",
	730:   "2y",
	1095:  "3y",
	36500: "unlimited",
}

var DeploymentRetentionStringToDays = map[string]int{
	"1d":        1,
	"1w":        7,
	"2w":        14,
	"1m":        30,
	"2m":        60,
	"3m":        90,
	"6m":        180,
	"1y":        365,
	"2y":        730,
	"3y":        1095,
	"unlimited": 36500,
}

type deploymentRetentionValue struct {
	PreviewDays                 int `json:"previewDays"`
	ProductionDays              int `json:"productionDays"`
	CanceledDays                int `json:"canceledDays"`
	ErroredDays                 int `json:"erroredDays"`
	ProductionDeploymentsToKeep int `json:"productionDeploymentsToKeep"`
}

type deploymentRetentionTarget struct {
	Level string `json:"level"`
	ID    string `json:"id"`
}

type deploymentRetentionPatchRequest struct {
	Target deploymentRetentionTarget `json:"target"`
	Value  deploymentRetentionValue  `json:"value"`
}

type deploymentRetentionResponse struct {
	Value deploymentRetentionValue `json:"value"`
}

func (v deploymentRetentionValue) toDeploymentExpirationResponse(teamID string) DeploymentExpirationResponse {
	return DeploymentExpirationResponse{
		DeploymentExpiration: DeploymentExpiration{
			ExpirationPreview:    v.PreviewDays,
			ExpirationProduction: v.ProductionDays,
			ExpirationCanceled:   v.CanceledDays,
			ExpirationErrored:    v.ErroredDays,
		},
		TeamID: teamID,
	}
}

// retentionDays converts a retention option such as "1m" to days. An empty
// option keeps the current value.
func retentionDays(option string, current int) (int, error) {
	if option == "" {
		return current, nil
	}
	days, ok := DeploymentRetentionStringToDays[option]
	if !ok {
		return 0, fmt.Errorf("invalid deployment retention %q", option)
	}
	return days, nil
}

// deploymentRetentionTeamID returns the team to send to /v1/settings/deployment-retention,
// which always needs one. Without a configured team it uses the token's default team.
func (c *Client) deploymentRetentionTeamID(ctx context.Context, teamID string) (string, error) {
	if id := c.TeamID(teamID); id != "" {
		return id, nil
	}
	user, err := c.GetUser(ctx)
	if err != nil {
		return "", fmt.Errorf("unable to resolve the default team: %w", err)
	}
	if user.DefaultTeamID == "" {
		return "", fmt.Errorf("no team_id is configured and the token has no default team")
	}
	return user.DefaultTeamID, nil
}

func (c *Client) getDeploymentRetentionValue(ctx context.Context, projectID, teamID string, raw bool) (deploymentRetentionValue, error) {
	query := url.Values{}
	query.Set("level", "project")
	query.Set("id", projectID)
	query.Set("teamId", teamID)
	if raw {
		query.Set("raw", "true")
	}
	u := fmt.Sprintf("%s/v1/settings/deployment-retention?%s", c.baseURL, query.Encode())

	tflog.Info(ctx, "getting deployment retention", map[string]any{
		"url": u,
	})
	var r deploymentRetentionResponse
	err := c.doRequest(clientRequest{
		ctx:    ctx,
		method: "GET",
		url:    u,
		body:   "",
	}, &r)
	return r.Value, err
}

// UpdateDeploymentRetention will update an existing deployment retention to the latest information.
func (c *Client) UpdateDeploymentRetention(ctx context.Context, request UpdateDeploymentRetentionRequest) (DeploymentExpirationResponse, error) {
	teamID, err := c.deploymentRetentionTeamID(ctx, request.TeamID)
	if err != nil {
		return DeploymentExpirationResponse{}, err
	}
	// The value is replaced as a whole, so carry over the fields Terraform doesn't manage.
	current, err := c.getDeploymentRetentionValue(ctx, request.ProjectID, teamID, false)
	if err != nil {
		return DeploymentExpirationResponse{}, err
	}
	value := current
	r := request.DeploymentRetention
	if value.PreviewDays, err = retentionDays(r.ExpirationPreview, current.PreviewDays); err != nil {
		return DeploymentExpirationResponse{}, err
	}
	if value.ProductionDays, err = retentionDays(r.ExpirationProduction, current.ProductionDays); err != nil {
		return DeploymentExpirationResponse{}, err
	}
	if value.CanceledDays, err = retentionDays(r.ExpirationCanceled, current.CanceledDays); err != nil {
		return DeploymentExpirationResponse{}, err
	}
	if value.ErroredDays, err = retentionDays(r.ExpirationErrored, current.ErroredDays); err != nil {
		return DeploymentExpirationResponse{}, err
	}

	u := fmt.Sprintf("%s/v1/settings/deployment-retention?teamId=%s", c.baseURL, url.QueryEscape(teamID))
	payload := string(mustMarshal(deploymentRetentionPatchRequest{
		Target: deploymentRetentionTarget{Level: "project", ID: request.ProjectID},
		Value:  value,
	}))

	tflog.Info(ctx, "updating deployment retention", map[string]any{
		"url":     u,
		"payload": payload,
	})
	var d deploymentRetentionResponse
	err = c.doRequest(clientRequest{
		ctx:    ctx,
		method: "PATCH",
		url:    u,
		body:   payload,
	}, &d)
	return d.Value.toDeploymentExpirationResponse(c.TeamID(request.TeamID)), err
}

// GetDeploymentRetention returns the deployment retention set on a given project.
// A project with none set reads as unlimited.
func (c *Client) GetDeploymentRetention(ctx context.Context, projectID, teamID string) (d DeploymentExpirationResponse, err error) {
	resolvedTeamID, err := c.deploymentRetentionTeamID(ctx, teamID)
	if err != nil {
		return d, err
	}
	value, err := c.getDeploymentRetentionValue(ctx, projectID, resolvedTeamID, true)
	var apiErr APIError
	if errors.As(err, &apiErr) && apiErr.Code == "setting_not_declared" {
		value = deploymentRetentionValue{
			PreviewDays:    36500,
			ProductionDays: 36500,
			CanceledDays:   36500,
			ErroredDays:    36500,
		}
		err = nil
	}
	if err != nil {
		return d, err
	}
	return value.toDeploymentExpirationResponse(c.TeamID(teamID)), nil
}
