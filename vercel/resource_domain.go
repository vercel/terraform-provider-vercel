package vercel

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

var (
	_ resource.Resource                = &domainResource{}
	_ resource.ResourceWithConfigure   = &domainResource{}
	_ resource.ResourceWithImportState = &domainResource{}
)

func newDomainResource() resource.Resource {
	return &domainResource{}
}

type domainResource struct {
	client *client.Client
}

func (r *domainResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_domain"
}

func (r *domainResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// Schema returns the schema information for a domain resource.
func (r *domainResource) Schema(_ context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Adds an apex domain you already own to a Vercel account or team. This does not buy, renew, transfer or cancel a registration. To route traffic to a project, use `vercel_project_domain`.\n\nIf the domain is already on the team, import it or use the `vercel_domain` data source.\n\n~> Deleting or replacing this resource removes the domain from the account and can disrupt DNS and aliases. Remove project domains first and move DNS away from Vercel before disabling a live zone. Vercel blocks removal of unexpired domains purchased through Vercel.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				Description:   "The lowercase apex domain name, such as `example.com`. Use Punycode for internationalized names.",
				Validators:    domainNameValidators,
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"team_id": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "The ID of the team the domain should exist under. Required when configuring a team resource if a default team has not been set in the provider.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured(), stringplanmodifier.UseNonNullStateForUnknown()},
			},
			"zone": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "Whether to enable a Vercel DNS zone. Omit to use the API default on creation and preserve the existing setting on import. Enabling the zone does not change nameservers at your registrar.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"id": schema.StringAttribute{
				Description:   "The unique identifier of the domain.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
			},
			"nameservers": schema.ListAttribute{
				Description: "A list of the current nameservers of the domain.",
				Computed:    true,
				ElementType: types.StringType,
			},
			"intended_nameservers": schema.ListAttribute{
				Description: "A list of the intended nameservers for the domain to point to Vercel DNS.",
				Computed:    true,
				ElementType: types.StringType,
			},
			"custom_nameservers": schema.ListAttribute{
				Description: "A list of custom nameservers for the domain to point to. Only applies to domains purchased with Vercel.",
				Computed:    true,
				ElementType: types.StringType,
			},
			"created_at": schema.Int64Attribute{
				Description: "Unix timestamp in milliseconds when the domain was added to Vercel.",
				Computed:    true,
			},
			"expires_at": schema.Int64Attribute{
				Description: "Timestamp in milliseconds at which the domain is set to expire. Null if not bought with Vercel.",
				Computed:    true,
			},
			"bought_at": schema.Int64Attribute{
				Description: "Timestamp in milliseconds when the domain was purchased, if it was purchased through Vercel.",
				Computed:    true,
			},
		},
	}
}

var domainNamePattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var domainNameValidators = []validator.String{
	stringvalidator.LengthAtMost(253),
	stringvalidator.RegexMatches(domainNamePattern, "Use a lowercase domain name such as example.com without a trailing dot."),
}

type domainModel struct {
	Name                types.String `tfsdk:"name"`
	ID                  types.String `tfsdk:"id"`
	TeamID              types.String `tfsdk:"team_id"`
	Zone                types.Bool   `tfsdk:"zone"`
	Nameservers         types.List   `tfsdk:"nameservers"`
	IntendedNameservers types.List   `tfsdk:"intended_nameservers"`
	CustomNameservers   types.List   `tfsdk:"custom_nameservers"`
	CreatedAt           types.Int64  `tfsdk:"created_at"`
	ExpiresAt           types.Int64  `tfsdk:"expires_at"`
	BoughtAt            types.Int64  `tfsdk:"bought_at"`
}

func setDomainState(ctx context.Context, state *tfsdk.State, out client.Domain) diag.Diagnostics {
	var diags diag.Diagnostics

	nameservers, diag := types.ListValueFrom(ctx, types.StringType, out.Nameservers)
	diags.Append(diag...)
	intendedNameservers, diag := types.ListValueFrom(ctx, types.StringType, out.IntendedNameservers)
	diags.Append(diag...)
	customNameservers, diag := types.ListValueFrom(ctx, types.StringType, out.CustomNameservers)
	diags.Append(diag...)

	if diags.HasError() {
		return diags
	}
	return state.Set(ctx, domainModel{
		Name:                types.StringValue(out.Name),
		ID:                  types.StringValue(out.ID),
		TeamID:              toTeamID(out.TeamID),
		Zone:                types.BoolValue(out.Zone),
		Nameservers:         nameservers,
		IntendedNameservers: intendedNameservers,
		CustomNameservers:   customNameservers,
		CreatedAt:           types.Int64PointerValue(out.CreatedAt),
		ExpiresAt:           types.Int64PointerValue(out.ExpiresAt),
		BoughtAt:            types.Int64PointerValue(out.BoughtAt),
	})
}

func (r *domainResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan domainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var zone *bool
	if !plan.Zone.IsUnknown() {
		zone = plan.Zone.ValueBoolPointer()
	}
	out, err := r.client.CreateDomain(ctx, plan.Name.ValueString(), plan.TeamID.ValueString(), zone)
	if err != nil {
		resp.Diagnostics.AddError("Error adding domain", err.Error())
		return
	}
	resp.Diagnostics.Append(setDomainState(ctx, &resp.State, out)...)
}

func (r *domainResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state domainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	out, err := r.client.GetDomain(ctx, state.Name.ValueString(), state.TeamID.ValueString())
	if client.NotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading domain", err.Error())
		return
	}
	resp.Diagnostics.Append(setDomainState(ctx, &resp.State, out)...)
}

func (r *domainResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan domainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	out, err := r.client.UpdateDomainZone(ctx, plan.Name.ValueString(), plan.TeamID.ValueString(), plan.Zone.ValueBool())
	if err != nil {
		resp.Diagnostics.AddError("Error updating domain zone", err.Error())
		return
	}
	resp.Diagnostics.Append(setDomainState(ctx, &resp.State, out)...)
}

func (r *domainResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state domainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.client.DeleteDomain(ctx, state.Name.ValueString(), state.TeamID.ValueString()); err != nil {
		resp.Diagnostics.AddError("Error deleting domain", err.Error())
	}
}

func (r *domainResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	teamID, name, ok := splitInto1Or2(req.ID)
	if !ok || strings.HasPrefix(req.ID, "/") || len(name) > 253 || !domainNamePattern.MatchString(name) {
		resp.Diagnostics.AddError("Error importing domain", fmt.Sprintf("Expected domain_name or team_id/domain_name, got %q.", req.ID))
		return
	}

	out, err := r.client.GetDomain(ctx, name, teamID)
	if err != nil {
		resp.Diagnostics.AddError("Error importing domain", err.Error())
		return
	}
	resp.Diagnostics.Append(setDomainState(ctx, &resp.State, out)...)
}
