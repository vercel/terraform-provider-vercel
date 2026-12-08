package client

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

const GitProviderCursorOrigin = "cursor-origin"

// GitRepository is the information Vercel requires and surfaces about which git provider and repository
// a project is linked with.
type GitRepository struct {
	Type string `json:"type"`
	Repo string `json:"repo"`
}

type OIDCTokenConfig struct {
	IssuerMode string `json:"issuerMode,omitempty"`
}

// EnvironmentVariable defines the information Vercel requires and surfaces about an environment variable
// that is associated with a project.
type EnvironmentVariable struct {
	Key                  string   `json:"key"`
	Value                string   `json:"value"`
	Target               []string `json:"target"`
	CustomEnvironmentIDs []string `json:"customEnvironmentIds"`
	GitBranch            *string  `json:"gitBranch,omitempty"`
	Type                 string   `json:"type"`
	Visibility           *string  `json:"visibility,omitempty"`
	ID                   string   `json:"id,omitempty"`
	TeamID               string   `json:"-"`
	Comment              string   `json:"comment"`
	Decrypted            *bool    `json:"decrypted"`
}

type DeploymentExpiration struct {
	ExpirationPreview    int `json:"expirationDays"`
	ExpirationProduction int `json:"expirationDaysProduction"`
	ExpirationCanceled   int `json:"expirationDaysCanceled"`
	ExpirationErrored    int `json:"expirationDaysErrored"`
}

// CreateProjectRequest defines the information necessary to create a project.
type CreateProjectRequest struct {
	BuildCommand                      *string               `json:"buildCommand"`
	CommandForIgnoringBuildStep       *string               `json:"commandForIgnoringBuildStep,omitempty"`
	DevCommand                        *string               `json:"devCommand"`
	EnableAffectedProjectsDeployments *bool                 `json:"enableAffectedProjectsDeployments,omitempty"`
	EnvironmentVariables              []EnvironmentVariable `json:"environmentVariables,omitempty"`
	Framework                         *string               `json:"framework"`
	GitRepository                     *GitRepository        `json:"gitRepository,omitempty"`
	InstallCommand                    *string               `json:"installCommand"`
	Name                              string                `json:"name"`
	OIDCTokenConfig                   *OIDCTokenConfig      `json:"oidcTokenConfig,omitempty"`
	OutputDirectory                   *string               `json:"outputDirectory"`
	PreviewDeploymentSuffix           *string               `json:"previewDeploymentSuffix"`
	RootDirectory                     *string               `json:"rootDirectory"`
	ServerlessFunctionRegion          string                `json:"serverlessFunctionRegion,omitempty"`
	ResourceConfig                    *ResourceConfig       `json:"resourceConfig,omitempty"`
	EnablePreviewFeedback             *bool                 `json:"enablePreviewFeedback,omitempty"`
	EnableProductionFeedback          *bool                 `json:"enableProductionFeedback,omitempty"`
	VercelAuthentication              *VercelAuthentication `json:"ssoProtection,omitempty"`
	PreviewDeploymentsDisabled        *bool                 `json:"previewDeploymentsDisabled,omitempty"`
}

// CreateProject will create a project within Vercel.
func (c *Client) CreateProject(ctx context.Context, teamID string, request CreateProjectRequest) (r ProjectResponse, err error) {
	url := fmt.Sprintf("%s/v8/projects", c.baseURL)
	if c.TeamID(teamID) != "" {
		url = fmt.Sprintf("%s?teamId=%s", url, c.TeamID(teamID))
	}

	payload := string(mustMarshal(request))
	tflog.Info(ctx, "creating project", map[string]any{
		"url": url,
	})
	err = c.doRequest(clientRequest{
		ctx:    ctx,
		method: "POST",
		url:    url,
		body:   payload,
	}, &r)
	if err != nil {
		return r, err
	}
	r.TeamID = c.TeamID(teamID)
	r.normalizeBuildMachineType()
	return r, err
}

// DeleteProject deletes a project within Vercel. Note that there is no need to explicitly
// remove every environment variable, as these cease to exist when a project is removed.
func (c *Client) DeleteProject(ctx context.Context, projectID, teamID string) error {
	url := fmt.Sprintf("%s/v8/projects/%s", c.baseURL, projectID)
	if c.TeamID(teamID) != "" {
		url = fmt.Sprintf("%s?teamId=%s", url, c.TeamID(teamID))
	}
	tflog.Info(ctx, "deleting project", map[string]any{
		"url": url,
	})
	return c.doRequest(clientRequest{
		ctx:    ctx,
		method: "DELETE",
		url:    url,
		body:   "",
	}, nil)
}

// Repository defines the information about a projects git connection.
type Repository struct {
	Type             string
	Repo             string
	ProductionBranch *string
	DeployHooks      []DeployHook
}

// getRepoNameFromURL is a helper method to extract the repo name from a GitLab URL.
// This is necessary as GitLab doesn't return the repository slug in the API response,
// Because this information isn't present, the only way to obtain it is to parse the URL.
func getRepoNameFromURL(url string) string {
	url = strings.TrimSuffix(url, ".git")
	urlParts := strings.Split(url, "/")

	return urlParts[len(urlParts)-1]
}

// Repository is a helper method to convert the ProjectResponse Repository information into a more
// digestible format.
func (r *ProjectResponse) Repository() *Repository {
	if r.Link == nil {
		return nil
	}
	switch r.Link.Type {
	case "github":
		return &Repository{
			Type:             "github",
			Repo:             fmt.Sprintf("%s/%s", r.Link.Org, r.Link.Repo),
			ProductionBranch: r.Link.ProductionBranch,
			DeployHooks:      r.Link.DeployHooks,
		}
	case GitProviderCursorOrigin:
		return &Repository{
			Type:             GitProviderCursorOrigin,
			Repo:             fmt.Sprintf("%s/%s", r.Link.Owner, r.Link.Repo),
			ProductionBranch: r.Link.ProductionBranch,
			DeployHooks:      r.Link.DeployHooks,
		}
	case "gitlab":
		return &Repository{
			Type:             "gitlab",
			Repo:             fmt.Sprintf("%s/%s", r.Link.ProjectNamespace, getRepoNameFromURL(r.Link.ProjectURL)),
			ProductionBranch: r.Link.ProductionBranch,
			DeployHooks:      r.Link.DeployHooks,
		}
	case "bitbucket":
		return &Repository{
			Type:             "bitbucket",
			Repo:             fmt.Sprintf("%s/%s", r.Link.Owner, r.Link.Slug),
			ProductionBranch: r.Link.ProductionBranch,
			DeployHooks:      r.Link.DeployHooks,
		}
	}
	return nil
}

// ProjectResponse defines the information Vercel returns about a project.
type ProjectResponse struct {
	AccountID                   string  `json:"accountId"`
	BuildCommand                *string `json:"buildCommand"`
	CommandForIgnoringBuildStep *string `json:"commandForIgnoringBuildStep"`
	DevCommand                  *string `json:"devCommand"`
	Framework                   *string `json:"framework"`
	ID                          string  `json:"id"`
	TeamID                      string  `json:"-"`
	InstallCommand              *string `json:"installCommand"`
	Link                        *struct {
		Type string `json:"type"`
		// github
		Org  string `json:"org"`
		Repo string `json:"repo"`
		// bitbucket and Cursor Origin
		Owner string `json:"owner"`
		Slug  string `json:"slug"`
		// gitlab
		ProjectNamespace string `json:"projectNamespace"`
		ProjectURL       string `json:"projectUrl"`
		ProjectID        int64  `json:"projectId,string"`
		// production branch
		ProductionBranch *string      `json:"productionBranch"`
		DeployHooks      []DeployHook `json:"deployHooks"`
	} `json:"link"`
	Name                                 string                      `json:"name"`
	OutputDirectory                      *string                     `json:"outputDirectory"`
	PreviewDeploymentSuffix              *string                     `json:"previewDeploymentSuffix"`
	RootDirectory                        *string                     `json:"rootDirectory"`
	ServerlessFunctionRegion             *string                     `json:"serverlessFunctionRegion"`
	VercelAuthentication                 *VercelAuthentication       `json:"ssoProtection"`
	Passport                             *Passport                   `json:"passport"`
	PasswordProtection                   *PasswordProtection         `json:"passwordProtection"`
	TrustedIps                           *TrustedIps                 `json:"trustedIps"`
	TrustedSources                       *TrustedSources             `json:"trustedSources"`
	OIDCTokenConfig                      *OIDCTokenConfig            `json:"oidcTokenConfig"`
	OptionsAllowlist                     *OptionsAllowlist           `json:"optionsAllowlist"`
	ProtectionBypass                     map[string]ProtectionBypass `json:"protectionBypass"`
	AutoExposeSystemEnvVars              *bool                       `json:"autoExposeSystemEnvs"`
	EnablePreviewFeedback                *bool                       `json:"enablePreviewFeedback"`
	EnableProductionFeedback             *bool                       `json:"enableProductionFeedback"`
	EnableAffectedProjectsDeployments    *bool                       `json:"enableAffectedProjectsDeployments"`
	PreviewDeploymentsDisabled           bool                        `json:"previewDeploymentsDisabled"`
	AutoAssignCustomDomains              bool                        `json:"autoAssignCustomDomains"`
	GitLFS                               bool                        `json:"gitLFS"`
	ServerlessFunctionZeroConfigFailover *bool                       `json:"serverlessFunctionZeroConfigFailover"`
	CustomerSupportCodeVisibility        bool                        `json:"customerSupportCodeVisibility"`
	GitForkProtection                    bool                        `json:"gitForkProtection"`
	ProductionDeploymentsFastLane        bool                        `json:"productionDeploymentsFastLane"`
	DirectoryListing                     bool                        `json:"directoryListing"`
	ProtectedSourcemaps                  bool                        `json:"protectedSourcemaps"`
	SkewProtectionMaxAge                 int                         `json:"skewProtectionMaxAge"`
	GitComments                          *GitComments                `json:"gitComments"`
	GitProviderOptions                   *GitProviderOptionsResponse `json:"gitProviderOptions"`
	Security                             *Security                   `json:"security"`
	DeploymentExpiration                 *DeploymentExpiration       `json:"deploymentExpiration"`
	ResourceConfig                       *ResourceConfigResponse     `json:"resourceConfig"`
	NodeVersion                          string                      `json:"nodeVersion"`
	Crons                                *ProjectCronsResponse       `json:"crons"`
	Features                             struct {
		WebAnalytics bool `json:"webAnalytics"`
	} `json:"features"`
}

type ProjectCronsResponse struct {
	DisabledAt *int `json:"disabledAt"`
	EnabledAt  int  `json:"enabled"`
}

type GitComments struct {
	OnCommit      bool `json:"onCommit"`
	OnPullRequest bool `json:"onPullRequest"`
}

type GitProviderOptions struct {
	RequireVerifiedCommits          *bool                        `json:"requireVerifiedCommits,omitempty"`
	CreateDeployments               *string                      `json:"createDeployments,omitempty"`
	DisableRepositoryDispatchEvents *bool                        `json:"disableRepositoryDispatchEvents,omitempty"`
	GitCommitStatus                 *bool                        `json:"gitCommitStatus,omitempty"`
	ConsolidatedGitCommitStatus     *ConsolidatedGitCommitStatus `json:"consolidatedGitCommitStatus,omitempty"`
}

type GitProviderOptionsResponse struct {
	RequireVerifiedCommits          *bool                        `json:"requireVerifiedCommits"`
	CreateDeployments               *string                      `json:"createDeployments"`
	DisableRepositoryDispatchEvents *bool                        `json:"disableRepositoryDispatchEvents"`
	GitCommitStatus                 *bool                        `json:"gitCommitStatus"`
	ConsolidatedGitCommitStatus     *ConsolidatedGitCommitStatus `json:"consolidatedGitCommitStatus"`
}

type ConsolidatedGitCommitStatus struct {
	Enabled           bool `json:"enabled"`
	PropagateFailures bool `json:"propagateFailures"`
}

type Security struct {
	AttackModeEnabled     bool   `json:"attackModeEnabled"`
	AttackModeActiveUntil *int64 `json:"attackModeActiveUntil"`
}

type ResourceConfigResponse struct {
	FunctionZeroConfigFailover *bool    `json:"functionZeroConfigFailover"`
	FunctionDefaultMemoryType  *string  `json:"functionDefaultMemoryType"`
	FunctionDefaultTimeout     *int64   `json:"functionDefaultTimeout"`
	FunctionDefaultRegions     []string `json:"functionDefaultRegions"`
	Fluid                      bool     `json:"fluid"`
	ElasticConcurrencyEnabled  bool     `json:"elasticConcurrencyEnabled"`
	BuildMachineType           string   `json:"buildMachineType"`
	BuildMachineSelection      string   `json:"buildMachineSelection"`
}

type ResourceConfig struct {
	FunctionDefaultMemoryType *string  `json:"functionDefaultMemoryType,omitempty"`
	FunctionDefaultTimeout    *int64   `json:"functionDefaultTimeout,omitempty"`
	FunctionDefaultRegions    []string `json:"functionDefaultRegions,omitempty"`
	Fluid                     *bool    `json:"fluid,omitempty"`
	ElasticConcurrencyEnabled *bool    `json:"elasticConcurrencyEnabled,omitempty"`
	BuildMachineType          *string  `json:"buildMachineType,omitempty"`
	BuildMachineSelection     *string  `json:"buildMachineSelection,omitempty"`
}

// normalizeBuildMachineType collapses the API's (buildMachineType, buildMachineSelection)
// pair into a single value for the provider: when selection is "elastic", the effective
// type is "elastic" regardless of the concrete buildMachineType returned by the API (which
// can auto-adjust between standard/enhanced/turbo). This mirrors the value the user sets
// in their Terraform config via `build_machine_type = "elastic"`.
func (r *ProjectResponse) normalizeBuildMachineType() {
	if r.ResourceConfig == nil {
		return
	}
	if r.ResourceConfig.BuildMachineSelection == "elastic" {
		r.ResourceConfig.BuildMachineType = "elastic"
	}
}

// GetProject retrieves information about an existing project from Vercel.
func (c *Client) GetProject(ctx context.Context, projectID, teamID string) (r ProjectResponse, err error) {
	url := fmt.Sprintf("%s/v10/projects/%s", c.baseURL, projectID)
	if c.TeamID(teamID) != "" {
		url = fmt.Sprintf("%s?teamId=%s", url, c.TeamID(teamID))
	}
	tflog.Info(ctx, "getting project", map[string]any{
		"url": url,
	})
	err = c.doRequest(clientRequest{
		ctx:    ctx,
		method: "GET",
		url:    url,
		body:   "",
	}, &r)
	if err != nil {
		return r, fmt.Errorf("unable to get project: %w", err)
	}

	switch {
	case strings.HasPrefix(r.AccountID, "team_"):
		r.TeamID = r.AccountID
	case r.AccountID != "":
		r.TeamID = ""
	default:
		r.TeamID = c.TeamID(teamID)
	}
	r.normalizeBuildMachineType()
	return r, err
}

// ListProjectsRequest selects a page of projects within an account.
type ListProjectsRequest struct {
	TeamID        string
	RepositoryURL string
	Limit         int
	Until         *int64
}

// ListProjectsResponse contains projects and the cursor for the next page.
type ListProjectsResponse struct {
	Projects   []ProjectResponse `json:"projects"`
	Pagination PageInfo          `json:"pagination"`
}

// ListProjectsPage reads one page using the default timestamp pagination.
func (c *Client) ListProjectsPage(ctx context.Context, request ListProjectsRequest) (ListProjectsResponse, error) {
	query := paginationQuery(url.Values{}, request.Limit, request.Until, nil)
	if teamID := c.TeamID(request.TeamID); teamID != "" {
		query.Set("teamId", teamID)
	}
	if request.RepositoryURL != "" {
		query.Set("repoUrl", request.RepositoryURL)
	}
	var response ListProjectsResponse
	err := c.doRequest(clientRequest{
		ctx:    ctx,
		method: "GET",
		url:    urlWithQuery(c.baseURL+"/v10/projects", query),
	}, &response)
	if err != nil {
		return ListProjectsResponse{}, fmt.Errorf("unable to list projects: %w", err)
	}
	for i := range response.Projects {
		project := &response.Projects[i]
		project.TeamID = c.TeamID(request.TeamID)
		if strings.HasPrefix(project.AccountID, "team_") {
			project.TeamID = project.AccountID
		} else if project.AccountID != "" {
			project.TeamID = ""
		}
		project.normalizeBuildMachineType()
	}
	return response, nil
}

// ListProjects lists all projects within an account.
func (c *Client) ListProjects(ctx context.Context, teamID string) ([]ProjectResponse, error) {
	return c.ListProjectsWithOptions(ctx, ListProjectsRequest{TeamID: teamID})
}

// ListProjectsWithOptions lists every page matching the supplied account and repository.
func (c *Client) ListProjectsWithOptions(ctx context.Context, request ListProjectsRequest) ([]ProjectResponse, error) {
	seen := make(map[int64]bool)
	return collectPages(func(until *int64) ([]ProjectResponse, PageInfo, error) {
		if until != nil {
			if seen[*until] {
				return nil, PageInfo{}, fmt.Errorf("project pagination cursor repeated")
			}
			seen[*until] = true
		}
		request.Until = until
		response, err := c.ListProjectsPage(ctx, request)
		return response.Projects, response.Pagination, err
	})
}

// UpdateProjectRequest defines the possible fields that can be updated within a vercel project.
// note that the values are all pointers, with many containing `omitempty` for serialisation.
// This is because the Vercel API behaves in the following manner:
// - a provided field will be updated
// - setting the field to an empty value (e.g. "") will remove the setting for that field.
// - omitting the value entirely from the request will _not_ update the field.
type UpdateProjectRequest struct {
	Passport                             **Passport                       `json:"passport,omitempty"`
	BuildCommand                         **string                         `json:"buildCommand,omitempty"`
	CommandForIgnoringBuildStep          **string                         `json:"commandForIgnoringBuildStep,omitempty"`
	DevCommand                           **string                         `json:"devCommand,omitempty"`
	Framework                            **string                         `json:"framework,omitempty"`
	InstallCommand                       **string                         `json:"installCommand,omitempty"`
	Name                                 *string                          `json:"name,omitempty"`
	OutputDirectory                      **string                         `json:"outputDirectory,omitempty"`
	PreviewDeploymentSuffix              **string                         `json:"previewDeploymentSuffix,omitempty"`
	RootDirectory                        **string                         `json:"rootDirectory,omitempty"`
	ServerlessFunctionRegion             string                           `json:"serverlessFunctionRegion,omitempty"`
	VercelAuthentication                 **VercelAuthentication           `json:"ssoProtection,omitempty"`
	PasswordProtection                   **PasswordProtectionWithPassword `json:"passwordProtection,omitempty"`
	TrustedIps                           **TrustedIps                     `json:"trustedIps,omitempty"`
	TrustedSources                       **TrustedSources                 `json:"trustedSources,omitempty"`
	OIDCTokenConfig                      **OIDCTokenConfig                `json:"oidcTokenConfig,omitempty"`
	OptionsAllowlist                     **OptionsAllowlist               `json:"optionsAllowlist,omitempty"`
	AutoExposeSystemEnvVars              *bool                            `json:"autoExposeSystemEnvs,omitempty"`
	EnablePreviewFeedback                *bool                            `json:"enablePreviewFeedback,omitempty"`
	EnableProductionFeedback             *bool                            `json:"enableProductionFeedback,omitempty"`
	EnableAffectedProjectsDeployments    *bool                            `json:"enableAffectedProjectsDeployments,omitempty"`
	PreviewDeploymentsDisabled           *bool                            `json:"previewDeploymentsDisabled,omitempty"`
	AutoAssignCustomDomains              *bool                            `json:"autoAssignCustomDomains,omitempty"`
	GitLFS                               *bool                            `json:"gitLFS,omitempty"`
	ServerlessFunctionZeroConfigFailover *bool                            `json:"serverlessFunctionZeroConfigFailover,omitempty"`
	CustomerSupportCodeVisibility        *bool                            `json:"customerSupportCodeVisibility,omitempty"`
	GitForkProtection                    *bool                            `json:"gitForkProtection,omitempty"`
	ProductionDeploymentsFastLane        *bool                            `json:"productionDeploymentsFastLane,omitempty"`
	DirectoryListing                     *bool                            `json:"directoryListing,omitempty"`
	ProtectedSourcemaps                  *bool                            `json:"protectedSourcemaps,omitempty"`
	SkewProtectionMaxAge                 *int                             `json:"skewProtectionMaxAge,omitempty"`
	GitComments                          *GitComments                     `json:"gitComments,omitempty"`
	GitProviderOptions                   *GitProviderOptions              `json:"gitProviderOptions,omitempty"`
	ResourceConfig                       *ResourceConfig                  `json:"resourceConfig,omitempty"`
	NodeVersion                          string                           `json:"nodeVersion,omitempty"`
}

// UpdateProject updates an existing projects configuration within Vercel.
func (c *Client) UpdateProject(ctx context.Context, projectID, teamID string, request UpdateProjectRequest) (r ProjectResponse, err error) {
	url := fmt.Sprintf("%s/v9/projects/%s", c.baseURL, projectID)
	if c.TeamID(teamID) != "" {
		url = fmt.Sprintf("%s?teamId=%s", url, c.TeamID(teamID))
	}
	payload := string(mustMarshal(request))
	tflog.Info(ctx, "updating project", map[string]any{
		"url": url,
	})
	err = c.doRequest(clientRequest{
		ctx:    ctx,
		method: "PATCH",
		url:    url,
		body:   payload,
	}, &r)
	if err != nil {
		return r, err
	}

	r.TeamID = c.TeamID(teamID)
	r.normalizeBuildMachineType()
	return r, err
}

type UpdateProductionBranchRequest struct {
	TeamID    string `json:"-"`
	ProjectID string `json:"-"`
	Branch    string `json:"branch"`
}

func (c *Client) UpdateProductionBranch(ctx context.Context, request UpdateProductionBranchRequest) (r ProjectResponse, err error) {
	url := fmt.Sprintf("%s/v9/projects/%s/branch", c.baseURL, request.ProjectID)
	if c.TeamID(request.TeamID) != "" {
		url = fmt.Sprintf("%s?teamId=%s", url, c.TeamID(request.TeamID))
	}
	payload := string(mustMarshal(request))
	tflog.Info(ctx, "updating project production branch", map[string]any{
		"url":     url,
		"payload": payload,
	})
	err = c.doRequest(clientRequest{
		ctx:    ctx,
		method: "PATCH",
		url:    url,
		body:   payload,
	}, &r)
	if err != nil {
		return r, err
	}
	r.TeamID = c.TeamID(c.TeamID(request.TeamID))
	r.normalizeBuildMachineType()
	return r, err
}

func (c *Client) UnlinkGitRepoFromProject(ctx context.Context, projectID, teamID string) (r ProjectResponse, err error) {
	url := fmt.Sprintf("%s/v9/projects/%s/link", c.baseURL, projectID)
	if c.TeamID(teamID) != "" {
		url = fmt.Sprintf("%s?teamId=%s", url, c.TeamID(teamID))
	}
	tflog.Info(ctx, "unlinking project git repo", map[string]any{
		"url": url,
	})
	err = c.doRequest(clientRequest{
		ctx:    ctx,
		method: "DELETE",
		url:    url,
	}, &r)
	if err != nil {
		return r, fmt.Errorf("error unlinking git repo: %w", err)
	}
	r.TeamID = c.TeamID(teamID)
	r.normalizeBuildMachineType()
	return r, err
}

type LinkGitRepoToProjectRequest struct {
	ProjectID string `json:"-"`
	TeamID    string `json:"-"`
	Type      string `json:"type"`
	Repo      string `json:"repo"`
}

func (c *Client) LinkGitRepoToProject(ctx context.Context, request LinkGitRepoToProjectRequest) (r ProjectResponse, err error) {
	url := fmt.Sprintf("%s/v9/projects/%s/link", c.baseURL, request.ProjectID)
	if c.TeamID(request.TeamID) != "" {
		url = fmt.Sprintf("%s?teamId=%s", url, c.TeamID(request.TeamID))
	}
	tflog.Info(ctx, "linking project git repo", map[string]any{
		"url": url,
	})
	payload := string(mustMarshal(request))
	err = c.doRequest(clientRequest{
		ctx:    ctx,
		method: "POST",
		url:    url,
		body:   payload,
	}, &r)
	if err != nil {
		return r, fmt.Errorf("error linking git repo: %w", err)
	}
	r.TeamID = c.TeamID(c.TeamID(request.TeamID))
	r.normalizeBuildMachineType()
	return r, err
}
