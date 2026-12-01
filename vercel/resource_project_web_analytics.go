package vercel

import (
	"context"
	"fmt"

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

var (
	_ resource.Resource                = &projectWebAnalyticsResource{}
	_ resource.ResourceWithConfigure   = &projectWebAnalyticsResource{}
	_ resource.ResourceWithImportState = &projectWebAnalyticsResource{}
)

type projectWebAnalyticsResource struct {
	client *client.Client
}

type projectWebAnalyticsModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	TeamID    types.String `tfsdk:"team_id"`
}

func newProjectWebAnalyticsResource() resource.Resource {
	return &projectWebAnalyticsResource{}
}

func (*projectWebAnalyticsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project_web_analytics"
}

func (r *projectWebAnalyticsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	var ok bool
	r.client, ok = req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *client.Client, got %T.", req.ProviderData))
	}
}

func (*projectWebAnalyticsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: `Enables [Vercel Web Analytics](https://vercel.com/docs/analytics) for an existing project. To collect events, also install the analytics package in your application and deploy it.

Web Analytics is available on Hobby, Pro, and Enterprise. Event charges and limits depend on your plan. Pro teams outside a trial may need a payment method before enabling it. See [Web Analytics pricing](https://vercel.com/docs/analytics/limits-and-pricing).

Deleting this resource disables Web Analytics without deleting the project.`,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The project ID.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"project_id": schema.StringAttribute{
				Required:      true,
				Description:   "The ID of the existing project to enable Web Analytics for.",
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"team_id": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "The ID of the team that owns the project. Defaults to the provider team.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured(), stringplanmodifier.UseNonNullStateForUnknown()},
			},
		},
	}
}

func (r *projectWebAnalyticsResource) enable(ctx context.Context, plan projectWebAnalyticsModel, diags *diag.Diagnostics) projectWebAnalyticsModel {
	if err := r.client.SetProjectWebAnalytics(ctx, plan.ProjectID.ValueString(), plan.TeamID.ValueString(), true); err != nil {
		diags.AddError("Error enabling project Web Analytics", err.Error())
		return plan
	}
	plan.ID = plan.ProjectID
	plan.TeamID = toTeamID(r.client.TeamID(plan.TeamID.ValueString()))
	return plan
}

func (r *projectWebAnalyticsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan projectWebAnalyticsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan = r.enable(ctx, plan, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	}
}

func (r *projectWebAnalyticsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state projectWebAnalyticsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.client.GetProject(ctx, state.ProjectID.ValueString(), state.TeamID.ValueString())
	if client.NotFound(err) || (err == nil && !project.Features.WebAnalytics) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading project Web Analytics", err.Error())
		return
	}
	state.TeamID = toTeamID(project.TeamID)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *projectWebAnalyticsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan projectWebAnalyticsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan = r.enable(ctx, plan, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	}
}

func (r *projectWebAnalyticsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state projectWebAnalyticsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.SetProjectWebAnalytics(ctx, state.ProjectID.ValueString(), state.TeamID.ValueString(), false); err != nil && !client.NotFound(err) {
		resp.Diagnostics.AddError("Error disabling project Web Analytics", err.Error())
	}
}

func (r *projectWebAnalyticsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	teamID, projectID, ok := splitInto1Or2(req.ID)
	if !ok {
		resp.Diagnostics.AddError("Invalid import ID", "Use project_id or team_id/project_id.")
		return
	}
	project, err := r.client.GetProject(ctx, projectID, teamID)
	if err != nil {
		resp.Diagnostics.AddError("Error importing project Web Analytics", err.Error())
		return
	}
	if !project.Features.WebAnalytics {
		resp.Diagnostics.AddError("Cannot import disabled Web Analytics", fmt.Sprintf("Web Analytics is not enabled for project %s.", projectID))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, projectWebAnalyticsModel{
		ID:        types.StringValue(project.ID),
		ProjectID: types.StringValue(project.ID),
		TeamID:    toTeamID(project.TeamID),
	})...)
}
