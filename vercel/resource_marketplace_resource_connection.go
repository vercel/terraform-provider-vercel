package vercel

import (
	"context"
	"fmt"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

type marketplaceResourceProjectConnection struct{ client *client.Client }
type marketplaceResourceProjectConnectionModel struct {
	ID           types.String `tfsdk:"id"`
	ResourceID   types.String `tfsdk:"resource_id"`
	ProjectID    types.String `tfsdk:"project_id"`
	TeamID       types.String `tfsdk:"team_id"`
	Environments types.Set    `tfsdk:"environments"`
}

func newMarketplaceResourceProjectConnectionResource() resource.Resource {
	return &marketplaceResourceProjectConnection{}
}
func (r *marketplaceResourceProjectConnection) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_marketplace_resource_connection"
}
func (r *marketplaceResourceProjectConnection) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	var ok bool
	r.client, ok = req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("Expected *client.Client, got %T", req.ProviderData))
	}
}
func (r *marketplaceResourceProjectConnection) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Connects an existing Marketplace product resource to a Vercel project. Vercel manages the generated environment variables. Destroying this connection disconnects the project and removes those variables; it does not delete the Marketplace resource or uninstall the integration.",
		Attributes: map[string]schema.Attribute{
			"id":           schema.StringAttribute{Computed: true, Description: "The project connection ID."},
			"resource_id":  schema.StringAttribute{Required: true, Description: "The Marketplace product resource ID.", Validators: []validator.String{stringvalidator.LengthAtLeast(1)}, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"project_id":   schema.StringAttribute{Required: true, Description: "The Vercel project ID.", Validators: []validator.String{stringvalidator.LengthAtLeast(1)}, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"team_id":      schema.StringAttribute{Optional: true, Computed: true, Description: "The Vercel team that owns the resource and project. Defaults to the provider team.", PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured(), stringplanmodifier.UseNonNullStateForUnknown()}},
			"environments": schema.SetAttribute{Required: true, ElementType: types.StringType, Description: "The project environments to connect: development, preview, or production.", Validators: []validator.Set{setvalidator.SizeAtLeast(1), setvalidator.ValueStringsAre(stringvalidator.OneOf("development", "preview", "production"))}},
		},
	}
}

func (v *marketplaceResourceProjectConnectionModel) setConnection(ctx context.Context, c client.MarketplaceProjectConnection, team string) diag.Diagnostics {
	v.ID, v.ProjectID, v.TeamID = types.StringValue(c.ID), types.StringValue(c.ProjectID), types.StringValue(team)
	var d diag.Diagnostics
	v.Environments, d = types.SetValueFrom(ctx, types.StringType, c.Environments)
	return d
}

func (r *marketplaceResourceProjectConnection) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan marketplaceResourceProjectConnectionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var envs []string
	resp.Diagnostics.Append(plan.Environments.ElementsAs(ctx, &envs, false)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, team, project := plan.ResourceID.ValueString(), r.client.TeamID(plan.TeamID.ValueString()), plan.ProjectID.ValueString()
	if team == "" {
		resp.Diagnostics.AddError("Vercel team required", "Set team_id or configure a team on the provider.")
		return
	}
	store, err := r.client.GetMarketplaceResource(ctx, id, team)
	if err != nil {
		resp.Diagnostics.AddError("Error reading Marketplace resource", err.Error())
		return
	}
	if store.Product.InstallationID == "" {
		resp.Diagnostics.AddError("Missing Marketplace installation ID", "The resource has no installation ID in the API response.")
		return
	}
	existing, err := r.client.ListMarketplaceProjectConnections(ctx, id, team)
	if err != nil {
		resp.Diagnostics.AddError("Error listing Marketplace project connections", err.Error())
		return
	}
	if err := checkMarketplaceConnectionOverlap(existing, project, "", envs); err != nil {
		resp.Diagnostics.AddError("Overlapping Marketplace project connection", err.Error())
		return
	}
	if err := r.client.ConnectMarketplaceResource(ctx, store, team, project, envs); err != nil {
		resp.Diagnostics.AddError("Error connecting Marketplace resource", err.Error())
		return
	}
	items, err := r.client.ListMarketplaceProjectConnections(ctx, id, team)
	if err != nil {
		resp.Diagnostics.AddError("Error reading new Marketplace project connection", err.Error())
		return
	}
	var match client.MarketplaceProjectConnection
	for _, c := range items {
		if c.ProjectID != project || len(c.Environments) != len(envs) {
			continue
		}
		if !slices.Equal(sortedEnvironmentCopy(c.Environments), sortedEnvironmentCopy(envs)) {
			continue
		}
		if match.ID != "" {
			resp.Diagnostics.AddError("Ambiguous Marketplace project connection", "More than one connection matched after create. Import the intended connection by ID.")
			return
		}
		match = c
	}
	if match.ID == "" {
		resp.Diagnostics.AddError("Missing Marketplace project connection", "The API accepted the connection but did not list it. Look up the connection before retrying.")
		return
	}
	resp.Diagnostics.Append(plan.setConnection(ctx, match, team)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func checkMarketplaceConnectionOverlap(items []client.MarketplaceProjectConnection, project, ignoreID string, envs []string) error {
	for _, c := range items {
		if c.ProjectID != project || c.ID == ignoreID {
			continue
		}
		for _, env := range c.Environments {
			if slices.Contains(envs, env) {
				return fmt.Errorf("project %s already has a connection (%s) for %s; manage that connection separately", project, c.ID, env)
			}
		}
	}
	return nil
}

func sortedEnvironmentCopy(values []string) []string {
	result := slices.Clone(values)
	slices.Sort(result)
	return result
}

func (r *marketplaceResourceProjectConnection) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state marketplaceResourceProjectConnectionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	found, err := r.readConnection(ctx, state.ResourceID.ValueString(), state.ID.ValueString(), state.TeamID.ValueString())
	if client.NotFound(err) || err == nil && found.ID == "" {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading Marketplace project connection", err.Error())
		return
	}
	resp.Diagnostics.Append(state.setConnection(ctx, found, state.TeamID.ValueString())...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *marketplaceResourceProjectConnection) readConnection(ctx context.Context, id, connection, team string) (client.MarketplaceProjectConnection, error) {
	items, err := r.client.ListMarketplaceProjectConnections(ctx, id, team)
	if err != nil {
		return client.MarketplaceProjectConnection{}, err
	}
	for _, c := range items {
		if c.ID == connection {
			return c, nil
		}
	}
	return client.MarketplaceProjectConnection{}, nil
}

func (r *marketplaceResourceProjectConnection) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state marketplaceResourceProjectConnectionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var envs []string
	resp.Diagnostics.Append(plan.Environments.ElementsAs(ctx, &envs, false)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, team, connection := state.ResourceID.ValueString(), state.TeamID.ValueString(), state.ID.ValueString()
	existing, err := r.client.ListMarketplaceProjectConnections(ctx, id, team)
	if err != nil {
		resp.Diagnostics.AddError("Error listing Marketplace project connections", err.Error())
		return
	}
	if err := checkMarketplaceConnectionOverlap(existing, state.ProjectID.ValueString(), connection, envs); err != nil {
		resp.Diagnostics.AddError("Overlapping Marketplace project connection", err.Error())
		return
	}
	updated, err := r.client.UpdateMarketplaceProjectConnection(ctx, id, connection, team, envs)
	if err != nil {
		resp.Diagnostics.AddError("Error updating Marketplace project connection", err.Error())
		return
	}
	resp.Diagnostics.Append(plan.setConnection(ctx, updated, team)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *marketplaceResourceProjectConnection) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state marketplaceResourceProjectConnectionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.DisconnectMarketplaceResource(ctx, state.ResourceID.ValueString(), state.ID.ValueString(), state.TeamID.ValueString())
	if err != nil && !client.NotFound(err) {
		resp.Diagnostics.AddError("Error disconnecting Marketplace resource", err.Error())
	}
}

func (r *marketplaceResourceProjectConnection) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	team, id, connection, ok := splitInto2Or3(req.ID)
	team = r.client.TeamID(team)
	if !ok || team == "" || id == "" || connection == "" {
		resp.Diagnostics.AddError("Invalid Marketplace connection ID", "Use team_id/resource_id/connection_id, or omit team_id with a team configured on the provider.")
		return
	}
	if _, err := r.client.GetMarketplaceResource(ctx, id, team); err != nil {
		resp.Diagnostics.AddError("Error reading Marketplace resource", err.Error())
		return
	}
	found, err := r.readConnection(ctx, id, connection, team)
	if err != nil {
		resp.Diagnostics.AddError("Error reading Marketplace project connection", err.Error())
		return
	}
	if found.ID == "" {
		resp.Diagnostics.AddError("Marketplace connection not found", fmt.Sprintf("No connection %s on resource %s.", connection, id))
		return
	}
	state := marketplaceResourceProjectConnectionModel{ResourceID: types.StringValue(id)}
	resp.Diagnostics.Append(state.setConnection(ctx, found, team)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
