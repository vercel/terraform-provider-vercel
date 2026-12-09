package vercel

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

const marketplaceAddendum = "https://vercel.com/legal/integration-marketplace-end-users-addendum"

func marketplacePolicyURLs(app client.MarketplaceIntegration) map[string]string {
	urls := map[string]string{"toc": marketplaceAddendum}
	if app.PrivacyURL != "" {
		urls["privacy"] = app.PrivacyURL
	}
	if app.EULAURL != "" {
		urls["eula"] = app.EULAURL
	}
	return urls
}

type marketplaceInstallationResource struct{ client *client.Client }
type marketplaceInstallationModel struct {
	ID               types.String `tfsdk:"id"`
	IntegrationID    types.String `tfsdk:"integration_id"`
	TeamID           types.String `tfsdk:"team_id"`
	Slug             types.String `tfsdk:"slug"`
	AcceptedPolicies types.Map    `tfsdk:"accepted_policies"`
}

func newMarketplaceInstallationResource() resource.Resource {
	return &marketplaceInstallationResource{}
}
func (r *marketplaceInstallationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_marketplace_installation"
}
func (r *marketplaceInstallationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	var ok bool
	r.client, ok = req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("Expected *client.Client, got %T", req.ProviderData))
	}
}
func (r *marketplaceInstallationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Installs a Marketplace integration on a Vercel team. Non-interactive installation is currently supported for Neon only, using the same terms flow as the Vercel CLI. For integrations that require a browser, install them in the Marketplace and use the vercel_marketplace_installation data source. Use vercel_integration_project_access to grant access to selected projects.",
		Attributes: map[string]schema.Attribute{
			"id":                schema.StringAttribute{Computed: true, Description: "The team installation ID."},
			"integration_id":    schema.StringAttribute{Required: true, Description: "The Marketplace listing ID, available from the vercel_marketplace_integration data source.", Validators: []validator.String{stringvalidator.LengthAtLeast(1)}, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"team_id":           schema.StringAttribute{Optional: true, Computed: true, Description: "The Vercel team ID. Defaults to the team configured on the provider.", PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured(), stringplanmodifier.UseNonNullStateForUnknown()}},
			"slug":              schema.StringAttribute{Computed: true, Description: "The integration slug."},
			"accepted_policies": schema.MapAttribute{Optional: true, WriteOnly: true, ElementType: types.StringType, Description: "The URLs you have reviewed and accepted, keyed by toc, privacy, or eula. Required when creating an installation. Write-only values require Terraform 1.11 or later."},
		},
	}
}
func (r *marketplaceInstallationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan marketplaceInstallationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	var policies types.Map
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("accepted_policies"), &policies)...)
	if resp.Diagnostics.HasError() {
		return
	}
	team := r.client.TeamID(plan.TeamID.ValueString())
	if team == "" {
		resp.Diagnostics.AddError("Vercel team required", "Set team_id or configure a team on the provider.")
		return
	}
	app, err := r.client.GetMarketplaceIntegration(ctx, plan.IntegrationID.ValueString(), team)
	if err != nil {
		resp.Diagnostics.AddError("Error reading Marketplace listing", err.Error())
		return
	}
	// Match the Vercel CLI's explicit allowlist for accepting policies without a browser or prompt.
	if app.Slug != "neon" || !app.IsMarketplace || app.Capabilities.RequiresBrowserInstall || app.SupportsInstallationBillingPlans {
		resp.Diagnostics.AddError("Marketplace integration requires installation outside Terraform", "Install this app in the Marketplace, then use the vercel_marketplace_installation data source.")
		return
	}
	var accepted map[string]string
	resp.Diagnostics.Append(policies.ElementsAs(ctx, &accepted, false)...)
	if resp.Diagnostics.HasError() {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	timestamps := map[string]string{}
	for policy, policyURL := range marketplacePolicyURLs(app) {
		if accepted[policy] != policyURL {
			resp.Diagnostics.AddAttributeError(path.Root("accepted_policies"), "Marketplace policy acceptance required", fmt.Sprintf("Review %s and include its exact URL under %q if you accept it.", policyURL, policy))
			continue
		}
		timestamps[policy] = now
	}
	if resp.Diagnostics.HasError() {
		return
	}
	installation, err := r.client.InstallMarketplaceIntegration(ctx, app.ID, team, timestamps)
	if err != nil {
		var apiErr client.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == 409 {
			resp.Diagnostics.AddError("Marketplace integration already installed", "Import the installation to manage it, or look it up using the vercel_marketplace_installation data source.")
		} else {
			resp.Diagnostics.AddError("Error installing Marketplace integration", err.Error())
		}
		return
	}
	if installation.ID == "" {
		resp.Diagnostics.AddError("Missing Marketplace installation ID", "Look up the installation on the team before retrying.")
		return
	}
	plan.setInstallation(installation, team)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (v *marketplaceInstallationModel) setInstallation(i client.MarketplaceInstallation, team string) {
	v.ID, v.IntegrationID, v.Slug, v.TeamID = types.StringValue(i.ID), types.StringValue(i.IntegrationID), types.StringValue(i.Slug), types.StringValue(team)
	v.AcceptedPolicies = types.MapNull(types.StringType)
}

func (r *marketplaceInstallationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state marketplaceInstallationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	installation, err := r.client.GetMarketplaceInstallation(ctx, state.ID.ValueString(), state.TeamID.ValueString())
	if client.NotFound(err) || err == nil && installation.DeleteRequestedAt != nil {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading Marketplace installation", err.Error())
		return
	}
	state.setInstallation(installation, state.TeamID.ValueString())
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *marketplaceInstallationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var state marketplaceInstallationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Policy attestations are used only when installing an app.
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *marketplaceInstallationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state marketplaceInstallationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, team := state.ID.ValueString(), state.TeamID.ValueString()
	items, err := r.client.ListMarketplaceResources(ctx, id, team)
	if err != nil {
		resp.Diagnostics.AddError("Error checking Marketplace installation for resources", err.Error())
		return
	}
	if len(items) != 0 {
		resp.Diagnostics.AddError("Marketplace installation still owns resources", "Remove or transfer its product resources before uninstalling the integration.")
		return
	}
	if err := r.client.UninstallMarketplaceIntegration(ctx, id, team); err != nil && !client.NotFound(err) {
		resp.Diagnostics.AddError("Error uninstalling Marketplace integration", err.Error())
	}
}

func (r *marketplaceInstallationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	team, id, ok := splitInto1Or2(req.ID)
	if !ok {
		resp.Diagnostics.AddError("Invalid Marketplace installation ID", "Use team_id/installation_id, or installation_id with a team configured on the provider.")
		return
	}
	team = r.client.TeamID(team)
	if team == "" || id == "" {
		resp.Diagnostics.AddError("Invalid Marketplace installation scope", "A team ID and an installation ID are required.")
		return
	}
	installation, err := r.client.GetMarketplaceInstallation(ctx, id, team)
	if err != nil {
		resp.Diagnostics.AddError("Error importing Marketplace installation", err.Error())
		return
	}
	if !installation.Active() || installation.InstallationType != "marketplace" || installation.Slug != "neon" {
		resp.Diagnostics.AddError("Unsupported Marketplace installation", "Only active native Neon installations can be managed. Use the vercel_marketplace_installation data source for other installations.")
		return
	}
	var state marketplaceInstallationModel
	state.setInstallation(installation, team)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
