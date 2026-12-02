package vercel

import (
	"context"
	"fmt"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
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
				Validators: []validator.Set{
					setvalidator.SizeBetween(1, projectStaticIPsMaxRegions),
					setvalidator.ValueStringsAre(stringvalidator.LengthBetween(1, 4)),
				},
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
	if !config.Builds.ValueBool() || config.Regions.IsUnknown() || config.Regions.IsNull() {
		return
	}
	if len(config.Regions.Elements()) > 1 {
		resp.Diagnostics.AddAttributeError(
			path.Root("builds"),
			"Invalid Static IPs configuration",
			"Builds can only use Static IPs when the project has a single region.",
		)
	}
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

func regionsFromSet(ctx context.Context, set types.Set, diags *diag.Diagnostics) []string {
	regions := []string{}
	diags.Append(set.ElementsAs(ctx, &regions, false)...)
	slices.Sort(regions)
	return regions
}

// apply sets the project's regions and builds. When builds stay on while the regions change,
// builds are switched off with the region change and back on afterwards, because the API
// rejects removing the region that carries builds.
func (r *projectStaticIPsResource) apply(ctx context.Context, plan ProjectStaticIPs, previous *ProjectStaticIPs, diags *diag.Diagnostics) (ProjectStaticIPs, bool) {
	regions := regionsFromSet(ctx, plan.Regions, diags)
	if diags.HasError() {
		return ProjectStaticIPs{}, false
	}
	builds := plan.Builds.ValueBool()

	regionsChanged := previous == nil || !slices.Equal(regions, regionsFromSet(ctx, previous.Regions, diags))
	rebuild := builds && regionsChanged && previous != nil && previous.Builds.ValueBool()

	firstBuilds := builds && !rebuild
	out, err := r.client.UpdateProjectStaticIPs(ctx, client.UpdateProjectStaticIPsRequest{
		TeamID:    plan.TeamID.ValueString(),
		ProjectID: plan.ProjectID.ValueString(),
		Regions:   &regions,
		Builds:    &firstBuilds,
	})
	if err == nil && rebuild {
		out, err = r.client.UpdateProjectStaticIPs(ctx, client.UpdateProjectStaticIPsRequest{
			TeamID:    plan.TeamID.ValueString(),
			ProjectID: plan.ProjectID.ValueString(),
			Builds:    &builds,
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

	current, err := r.client.GetProjectStaticIPs(ctx, plan.ProjectID.ValueString(), plan.TeamID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading Project Static IPs",
			fmt.Sprintf("Could not get Project Static IPs %s %s, unexpected error: %s", plan.TeamID.ValueString(), plan.ProjectID.ValueString(), err),
		)
		return
	}
	if !current.Enabled {
		if err := r.client.SetProjectStaticIPsEnabled(ctx, plan.ProjectID.ValueString(), plan.TeamID.ValueString(), true); err != nil {
			resp.Diagnostics.AddError(
				"Error enabling Project Static IPs",
				"Could not enable Static IPs for the project, unexpected error: "+err.Error(),
			)
			return
		}
	}
	previous, d := responseToProjectStaticIPs(current)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}

	result, ok := r.apply(ctx, plan, &previous, &resp.Diagnostics)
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
	var plan, state ProjectStaticIPs
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	result, ok := r.apply(ctx, plan, &state, &resp.Diagnostics)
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

	regions := []string{}
	builds := false
	_, err := r.client.UpdateProjectStaticIPs(ctx, client.UpdateProjectStaticIPsRequest{
		TeamID:    state.TeamID.ValueString(),
		ProjectID: state.ProjectID.ValueString(),
		Regions:   &regions,
		Builds:    &builds,
	})
	if client.NotFound(err) {
		return
	}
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
