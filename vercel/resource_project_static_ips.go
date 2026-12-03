package vercel

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

var (
	_ resource.Resource                   = &projectStaticIPsResource{}
	_ resource.ResourceWithConfigure      = &projectStaticIPsResource{}
	_ resource.ResourceWithImportState    = &projectStaticIPsResource{}
	_ resource.ResourceWithModifyPlan     = &projectStaticIPsResource{}
	_ resource.ResourceWithValidateConfig = &projectStaticIPsResource{}
)

const projectStaticIPsMaxRegions = 3

func newProjectStaticIPsResource() resource.Resource {
	return &projectStaticIPsResource{}
}

type projectStaticIPsResource struct {
	client *client.Client
}

func (r *projectStaticIPsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project_static_ips"
}

func (r *projectStaticIPsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *client.Client, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}
	r.client = client
}

func (r *projectStaticIPsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: `
Provides a Project Static IPs resource.

Static IPs route a project's outbound traffic through a fixed set of egress IP addresses in each selected region, so the services it calls can allowlist them. For more detail, see the [Static IPs documentation](https://vercel.com/docs/networking/static-ips).

Static IPs are available on Pro and Enterprise plans and incur charges on your account. Enabling them requires a token that can manage the team's billing.

To read an existing project's Static IPs, use the [vercel_project_static_ips data source](../data-sources/project_static_ips).

Deleting this resource disconnects every region and turns Static IPs off for the project.`,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The unique identifier for this resource.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"project_id": schema.StringAttribute{
				Required:      true,
				Description:   "The ID of the Project to enable Static IPs for.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"team_id": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "The ID of the team the Project exists under. Required when configuring a team resource if a default team has not been set in the provider.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured(), stringplanmodifier.UseNonNullStateForUnknown()},
			},
			"regions": schema.SetAttribute{
				Required:    true,
				ElementType: types.StringType,
				Description: fmt.Sprintf("The regions to route outbound traffic through Static IPs in, for example `iad1`. Between 1 and %d regions.", projectStaticIPsMaxRegions),
			},
			"builds": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Whether builds also use Static IPs. Only supported with a single region.",
			},
			"ip_addresses": schema.MapAttribute{
				Computed:      true,
				ElementType:   types.ListType{ElemType: types.StringType},
				Description:   "The egress IP addresses of the project, keyed by region.",
				PlanModifiers: []planmodifier.Map{mapplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

type ProjectStaticIPs struct {
	ID          types.String `tfsdk:"id"`
	ProjectID   types.String `tfsdk:"project_id"`
	TeamID      types.String `tfsdk:"team_id"`
	Regions     types.Set    `tfsdk:"regions"`
	Builds      types.Bool   `tfsdk:"builds"`
	IPAddresses types.Map    `tfsdk:"ip_addresses"`
}

func responseToProjectStaticIPs(out client.ProjectStaticIPs) (ProjectStaticIPs, diag.Diagnostics) {
	var diags diag.Diagnostics
	regions, d := types.SetValueFrom(context.Background(), types.StringType, out.Regions)
	diags.Append(d...)
	ipAddresses, d := types.MapValueFrom(context.Background(), types.ListType{ElemType: types.StringType}, out.IPAddresses)
	diags.Append(d...)
	return ProjectStaticIPs{
		ID:          types.StringValue(out.ProjectID),
		ProjectID:   types.StringValue(out.ProjectID),
		TeamID:      toTeamID(out.TeamID),
		Regions:     regions,
		Builds:      types.BoolValue(out.Builds),
		IPAddresses: ipAddresses,
	}, diags
}

func (r *projectStaticIPsResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config ProjectStaticIPs
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(validateProjectStaticIPsConfig(config)...)
}

func validateProjectStaticIPsConfig(config ProjectStaticIPs) diag.Diagnostics {
	var diags diag.Diagnostics
	if config.Regions.IsUnknown() || config.Regions.IsNull() {
		return diags
	}
	regions := config.Regions.Elements()
	if len(regions) < 1 || len(regions) > projectStaticIPsMaxRegions {
		diags.AddAttributeError(path.Root("regions"), "Invalid Static IPs regions", fmt.Sprintf("Between 1 and %d regions must be specified.", projectStaticIPsMaxRegions))
	}
	for _, value := range regions {
		if value.IsNull() {
			diags.AddAttributeError(path.Root("regions"), "Invalid Static IPs region", "Regions must not contain null values.")
			continue
		}
		if value.IsUnknown() {
			continue
		}
		region := value.(types.String).ValueString()
		if len(region) == 0 || len(region) > 4 || strings.TrimSpace(region) != region {
			diags.AddAttributeError(path.Root("regions"), "Invalid Static IPs region", "Each region must be a non-empty region code of at most 4 characters with no surrounding whitespace, for example iad1.")
		}
	}
	if config.Builds.ValueBool() && len(regions) > 1 {
		diags.AddAttributeError(
			path.Root("builds"),
			"Invalid Static IPs configuration",
			"Builds can only use Static IPs when the project has a single region.",
		)
	}
	return diags
}

func (p ProjectStaticIPs) regions(ctx context.Context) ([]string, diag.Diagnostics) {
	diags := validateProjectStaticIPsConfig(p)
	if p.Regions.IsNull() || p.Regions.IsUnknown() || p.Builds.IsNull() || p.Builds.IsUnknown() {
		diags.AddError("Invalid Static IPs configuration", "Regions and builds must be known before applying Static IPs settings.")
	}
	if diags.HasError() {
		return nil, diags
	}
	var regions []string
	diags.Append(p.Regions.ElementsAs(ctx, &regions, false)...)
	return regions, diags
}

// ModifyPlan marks the IP addresses as unknown when the regions change, since each region has its own IPs.
func (r *projectStaticIPsResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var plan, state ProjectStaticIPs
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Regions.Equal(state.Regions) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("ip_addresses"), types.MapUnknown(types.ListType{ElemType: types.StringType}))...)
	}
}

// apply turns builds off with the region change and back on afterwards, because the API
// rejects removing the region that carries builds.
func (r *projectStaticIPsResource) apply(ctx context.Context, plan ProjectStaticIPs, regions []string, diags *diag.Diagnostics) (ProjectStaticIPs, bool) {
	buildsOff, buildsOn := false, true
	out, err := r.client.UpdateProjectStaticIPs(ctx, client.UpdateProjectStaticIPsRequest{
		TeamID:    plan.TeamID.ValueString(),
		ProjectID: plan.ProjectID.ValueString(),
		Regions:   &regions,
		Builds:    &buildsOff,
	})
	if err == nil && plan.Builds.ValueBool() {
		out, err = r.client.UpdateProjectStaticIPs(ctx, client.UpdateProjectStaticIPsRequest{
			TeamID:    plan.TeamID.ValueString(),
			ProjectID: plan.ProjectID.ValueString(),
			Builds:    &buildsOn,
		})
	}
	if err != nil {
		diags.AddError(
			"Error configuring Project Static IPs",
			"Could not configure Project Static IPs, unexpected error: "+err.Error(),
		)
		return ProjectStaticIPs{}, false
	}

	result, d := responseToProjectStaticIPs(out)
	diags.Append(d...)
	return result, !diags.HasError()
}

func (r *projectStaticIPsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ProjectStaticIPs
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	regions, diags := plan.regions(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Keep the identity before the first mutation: an opt-in can commit even if its response fails.
	initial, d := responseToProjectStaticIPs(client.ProjectStaticIPs{
		TeamID:      r.client.TeamID(plan.TeamID.ValueString()),
		ProjectID:   plan.ProjectID.ValueString(),
		Regions:     []string{},
		IPAddresses: map[string][]string{},
	})
	resp.Diagnostics.Append(d...)
	resp.Diagnostics.Append(resp.State.Set(ctx, initial)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.client.SetProjectStaticIPsEnabled(ctx, plan.ProjectID.ValueString(), plan.TeamID.ValueString(), true); err != nil {
		resp.Diagnostics.AddError(
			"Error enabling Project Static IPs",
			"Could not enable Static IPs for the project, unexpected error: "+err.Error(),
		)
		return
	}

	result, ok := r.apply(ctx, plan, regions, &resp.Diagnostics)
	if !ok {
		return
	}
	tflog.Info(ctx, "enabled project static ips", map[string]any{"team_id": result.TeamID.ValueString(), "project_id": result.ProjectID.ValueString()})
	resp.Diagnostics.Append(resp.State.Set(ctx, result)...)
}

func (r *projectStaticIPsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ProjectStaticIPs
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	out, err := r.client.GetProjectStaticIPs(ctx, state.ProjectID.ValueString(), state.TeamID.ValueString())
	if client.NotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	var missingNetwork *client.ProjectStaticIPsNetworkNotFoundError
	if errors.As(err, &missingNetwork) {
		if !out.Enabled {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddWarning(
			"Static IPs network unavailable",
			fmt.Sprintf("%s. Keeping the last known Static IPs state so the resource can still be destroyed. Retry refresh when the network is available.", err),
		)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading Project Static IPs",
			fmt.Sprintf("Could not get Project Static IPs %s %s, unexpected error: %s", state.TeamID.ValueString(), state.ProjectID.ValueString(), err),
		)
		return
	}

	if !out.Enabled {
		resp.State.RemoveResource(ctx)
		return
	}

	result, diags := responseToProjectStaticIPs(out)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	tflog.Info(ctx, "read project static ips", map[string]any{"team_id": result.TeamID.ValueString(), "project_id": result.ProjectID.ValueString()})
	resp.Diagnostics.Append(resp.State.Set(ctx, result)...)
}

func (r *projectStaticIPsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan ProjectStaticIPs
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	regions, diags := plan.regions(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	result, ok := r.apply(ctx, plan, regions, &resp.Diagnostics)
	if !ok {
		return
	}
	tflog.Info(ctx, "updated project static ips", map[string]any{"team_id": result.TeamID.ValueString(), "project_id": result.ProjectID.ValueString()})
	resp.Diagnostics.Append(resp.State.Set(ctx, result)...)
}

func (r *projectStaticIPsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ProjectStaticIPs
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.DisconnectProjectStaticIPs(ctx, state.ProjectID.ValueString(), state.TeamID.ValueString())
	if err == nil {
		err = r.client.SetProjectStaticIPsEnabled(ctx, state.ProjectID.ValueString(), state.TeamID.ValueString(), false)
	}
	if client.NotFound(err) {
		return
	}
	if err != nil {
		resp.Diagnostics.AddError(
			"Error disabling Project Static IPs",
			fmt.Sprintf("Could not disable Project Static IPs %s %s, unexpected error: %s", state.TeamID.ValueString(), state.ProjectID.ValueString(), err),
		)
		return
	}
	tflog.Info(ctx, "disabled project static ips", map[string]any{"team_id": state.TeamID.ValueString(), "project_id": state.ProjectID.ValueString()})
}

func (r *projectStaticIPsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	teamID, projectID, ok := splitInto1Or2(req.ID)
	if !ok {
		resp.Diagnostics.AddError(
			"Error importing Project Static IPs",
			fmt.Sprintf("Invalid id '%s' specified. should be in format \"team_id/project_id\" or \"project_id\"", req.ID),
		)
		return
	}

	out, err := r.client.GetProjectStaticIPs(ctx, projectID, teamID)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading Project Static IPs",
			fmt.Sprintf("Could not get Project Static IPs %s %s, unexpected error: %s", teamID, projectID, err),
		)
		return
	}
	if !out.Enabled {
		resp.Diagnostics.AddError(
			"Cannot import disabled Project Static IPs",
			fmt.Sprintf("Static IPs are not enabled for project %s", projectID),
		)
		return
	}
	result, diags := responseToProjectStaticIPs(out)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, result)...)
}
