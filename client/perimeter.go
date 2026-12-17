package client

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// PerimeterMetadata is the identity and version metadata of a Perimeter.
type PerimeterMetadata struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	OwnerID   string `json:"ownerId"`
	Version   int64  `json:"version"`
	CreatedAt string `json:"createdAt"`
}

// PerimeterEmpty is the empty JSON object used by the API to select a variant.
type PerimeterEmpty struct{}

// PerimeterInternetPolicy is the API-only policy variant. The provider reads it
// and always writes PerimeterUserPolicy.
type PerimeterInternetPolicy struct {
	AllowedCIDRs   []string `json:"allowedCidrs,omitempty"`
	DeniedCIDRs    []string `json:"deniedCidrs,omitempty"`
	AllowedDomains []string `json:"allowedDomains,omitempty"`
}

type PerimeterUserPolicy struct {
	AllowedCIDRs   []string                  `json:"allowedCidrs,omitempty"`
	DeniedCIDRs    []string                  `json:"deniedCidrs,omitempty"`
	AllowedDomains map[string]PerimeterEmpty `json:"allowedDomains,omitempty"`
	DeniedDomains  []string                  `json:"deniedDomains,omitempty"`
}

// PerimeterPolicy sets exactly one of its fields.
type PerimeterPolicy struct {
	Denied   *PerimeterEmpty          `json:"denied,omitempty"`
	Internet *PerimeterInternetPolicy `json:"internet,omitempty"`
	User     *PerimeterUserPolicy     `json:"user,omitempty"`
}

type PerimeterSecureComputeNetwork struct {
	NetworkID string `json:"networkId"`
	Region    string `json:"region"`
}

type PerimeterSecureComputeRoute struct {
	Networks []PerimeterSecureComputeNetwork `json:"networks"`
}

// PerimeterTrafficRoute sets exactly one of its fields.
type PerimeterTrafficRoute struct {
	DirectInternet *PerimeterEmpty              `json:"directInternet,omitempty"`
	SecureCompute  *PerimeterSecureComputeRoute `json:"secureCompute,omitempty"`
}

type PerimeterRouteMatch struct {
	Domains []string `json:"domains,omitempty"`
	CIDRs   []string `json:"cidrs,omitempty"`
}

// PerimeterRouteRule sets exactly one of UseDefault or Route.
type PerimeterRouteRule struct {
	Match      PerimeterRouteMatch    `json:"match"`
	UseDefault *PerimeterEmpty        `json:"useDefault,omitempty"`
	Route      *PerimeterTrafficRoute `json:"route,omitempty"`
}

// PerimeterAuthorizedWorkload sets exactly one of ProjectID or AllProjects.
// Enforced requires AllProjects. The API refuses it on create, and a
// replacement that omits it stops enforcement.
type PerimeterAuthorizedWorkload struct {
	OwnerID      string `json:"ownerId"`
	ProjectID    string `json:"projectId,omitempty"`
	AllProjects  bool   `json:"allProjects,omitempty"`
	WorkloadType string `json:"workloadType"`
	Enforced     bool   `json:"enforced,omitempty"`
}

// Perimeter is a Perimeter and its active configuration.
type Perimeter struct {
	Metadata            PerimeterMetadata             `json:"metadata"`
	AuthorizedWorkloads []PerimeterAuthorizedWorkload `json:"authorizedWorkloads,omitempty"`
	Policy              *PerimeterPolicy              `json:"policy,omitempty"`
	DefaultRoute        PerimeterTrafficRoute         `json:"defaultRoute"`
	Routes              []PerimeterRouteRule          `json:"routes,omitempty"`
}

// PerimeterConflict reports that a Perimeter changed after the version used
// for a mutation was read.
func PerimeterConflict(err error) bool {
	var apiErr APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == 409 && apiErr.Code == "conflict"
}

// PerimeterEnforcementConflict reports that another Perimeter of the team
// already enforces a workload type.
func PerimeterEnforcementConflict(err error) bool {
	var apiErr APIError
	return errors.As(err, &apiErr) && apiErr.Code == "perimeter_enforcement_conflict"
}

// PerimeterWorkloadsStillAuthorized reports that a Perimeter cannot be deleted
// because it still authorizes workloads.
func PerimeterWorkloadsStillAuthorized(err error) bool {
	var apiErr APIError
	return errors.As(err, &apiErr) && apiErr.Code == "perimeter_workloads_still_authorized"
}

func (c *Client) perimeterURL(teamID, path string, query url.Values) string {
	if query == nil {
		query = url.Values{}
	}
	if tid := c.TeamID(teamID); tid != "" {
		query.Set("teamId", tid)
	}
	u := fmt.Sprintf("%s/v1/perimeters%s", c.baseURL, path)
	if encoded := query.Encode(); encoded != "" {
		u += "?" + encoded
	}
	return u
}

func versionQuery(previousVersion int64) url.Values {
	return url.Values{"previousVersion": []string{strconv.FormatInt(previousVersion, 10)}}
}

type CreatePerimeterMetadata struct {
	Name string `json:"name"`
}

type CreatePerimeterRequest struct {
	TeamID              string                        `json:"-"`
	Metadata            CreatePerimeterMetadata       `json:"metadata"`
	Policy              *PerimeterPolicy              `json:"policy,omitempty"`
	AuthorizedWorkloads []PerimeterAuthorizedWorkload `json:"authorizedWorkloads,omitempty"`
	DefaultRoute        PerimeterTrafficRoute         `json:"defaultRoute"`
	Routes              []PerimeterRouteRule          `json:"routes,omitempty"`
}

func (c *Client) CreatePerimeter(ctx context.Context, req CreatePerimeterRequest) (p Perimeter, err error) {
	u := c.perimeterURL(req.TeamID, "", nil)
	body := string(mustMarshal(req))
	tflog.Info(ctx, "Creating Perimeter", map[string]any{"url": u, "body": body})
	err = c.doRequest(clientRequest{
		ctx:    ctx,
		method: "POST",
		url:    u,
		body:   body,
	}, &p)
	return p, err
}

type GetPerimeterRequest struct {
	TeamID string
	// IDOrName is a Perimeter ID, or a current or former Perimeter name.
	IDOrName string
}

func (c *Client) GetPerimeter(ctx context.Context, req GetPerimeterRequest) (p Perimeter, err error) {
	u := c.perimeterURL(req.TeamID, "/"+url.PathEscape(req.IDOrName), nil)
	tflog.Info(ctx, "Reading Perimeter", map[string]any{"url": u})
	err = c.doRequest(clientRequest{
		ctx:    ctx,
		method: "GET",
		url:    u,
	}, &p)
	return p, err
}

// PutPerimeterRequest replaces the whole configuration of a Perimeter.
type PutPerimeterRequest struct {
	TeamID              string                        `json:"-"`
	PerimeterID         string                        `json:"-"`
	PreviousVersion     int64                         `json:"-"`
	Policy              *PerimeterPolicy              `json:"policy"`
	AuthorizedWorkloads []PerimeterAuthorizedWorkload `json:"authorizedWorkloads"`
	DefaultRoute        PerimeterTrafficRoute         `json:"defaultRoute"`
	Routes              []PerimeterRouteRule          `json:"routes,omitempty"`
	Description         string                        `json:"description,omitempty"`
}

func (c *Client) PutPerimeter(ctx context.Context, req PutPerimeterRequest) (p Perimeter, err error) {
	if req.AuthorizedWorkloads == nil {
		req.AuthorizedWorkloads = []PerimeterAuthorizedWorkload{}
	}
	u := c.perimeterURL(req.TeamID, "/"+url.PathEscape(req.PerimeterID), versionQuery(req.PreviousVersion))
	body := string(mustMarshal(req))
	tflog.Info(ctx, "Replacing Perimeter", map[string]any{"url": u, "body": body})
	err = c.doRequest(clientRequest{
		ctx:    ctx,
		method: "PUT",
		url:    u,
		body:   body,
	}, &p)
	return p, err
}

type RenamePerimeterRequest struct {
	TeamID          string `json:"-"`
	PerimeterID     string `json:"-"`
	PreviousVersion int64  `json:"-"`
	Name            string `json:"name"`
	Description     string `json:"description,omitempty"`
}

func (c *Client) RenamePerimeter(ctx context.Context, req RenamePerimeterRequest) (p Perimeter, err error) {
	u := c.perimeterURL(req.TeamID, "/"+url.PathEscape(req.PerimeterID)+"/rename", versionQuery(req.PreviousVersion))
	body := string(mustMarshal(req))
	tflog.Info(ctx, "Renaming Perimeter", map[string]any{"url": u, "body": body})
	err = c.doRequest(clientRequest{
		ctx:    ctx,
		method: "POST",
		url:    u,
		body:   body,
	}, &p)
	return p, err
}

type DeletePerimeterRequest struct {
	TeamID          string
	PerimeterID     string
	PreviousVersion int64
}

func (c *Client) DeletePerimeter(ctx context.Context, req DeletePerimeterRequest) error {
	u := c.perimeterURL(req.TeamID, "/"+url.PathEscape(req.PerimeterID), versionQuery(req.PreviousVersion))
	tflog.Info(ctx, "Deleting Perimeter", map[string]any{"url": u})
	return c.doRequest(clientRequest{
		ctx:    ctx,
		method: "DELETE",
		url:    u,
	}, nil)
}
