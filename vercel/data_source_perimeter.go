package vercel

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

var (
	_ datasource.DataSource              = &perimeterDataSource{}
	_ datasource.DataSourceWithConfigure = &perimeterDataSource{}
)

func newPerimeterDataSource() datasource.DataSource {
	return &perimeterDataSource{}
}

type perimeterDataSource struct {
	client *client.Client
}

type perimeterDataSourceModel struct {
	ID                  types.String `tfsdk:"id"`
	TeamID              types.String `tfsdk:"team_id"`
	Name                types.String `tfsdk:"name"`
	Version             types.Int64  `tfsdk:"version"`
	Policy              types.Object `tfsdk:"policy"`
	AuthorizedWorkloads types.Set    `tfsdk:"authorized_workload"`
	DefaultRoute        types.Object `tfsdk:"default_route"`
	Routes              types.Set    `tfsdk:"route"`
}

func (d *perimeterDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_perimeter"
}

func (d *perimeterDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected DataSource Configure Type",
			fmt.Sprintf("Expected *client.Client, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}
	d.client = c
}

func perimeterDataSourceNetworks(description string) schema.SetNestedAttribute {
	return schema.SetNestedAttribute{
		Computed:    true,
		Description: description,
		NestedObject: schema.NestedAttributeObject{
			Attributes: map[string]schema.Attribute{
				"network_id": schema.StringAttribute{Computed: true, Description: "The ID of the Secure Compute network."},
				"region":     schema.StringAttribute{Computed: true, Description: "The Vercel region of the network, such as `iad1`."},
			},
		},
	}
}

func (d *perimeterDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	stringSet := func(description string) schema.SetAttribute {
		return schema.SetAttribute{Computed: true, ElementType: types.StringType, Description: description}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Provides information about an existing Perimeter, the network policy and outbound route behind Egress Firewall.\n\n" + perimeterBetaNotice,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The ID of the Perimeter. Specify exactly one of `id` or `name`.",
				Validators: []validator.String{
					stringvalidator.ExactlyOneOf(path.MatchRoot("name")),
					stringvalidator.RegexMatches(perimeterIDRegex, "must be a Perimeter ID starting with `pmtr_`"),
				},
			},
			"name": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The current name of the Perimeter. Specify exactly one of `id` or `name`.",
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 100),
					stringvalidator.RegexMatches(perimeterNameRegex, "must use lowercase letters, numbers, and hyphens, and start and end with a letter or number"),
				},
			},
			"team_id": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The ID of the team that owns the Perimeter. Required when configuring a team data source if a default team has not been set in the provider.",
			},
			"version": schema.Int64Attribute{
				Computed:    true,
				Description: "The current version of the Perimeter.",
			},
			"policy": schema.SingleNestedAttribute{
				Computed:    true,
				Description: "Which destinations workloads can reach. All lists empty and `block_all` false means all public destinations are allowed.",
				Attributes: map[string]schema.Attribute{
					"block_all":       schema.BoolAttribute{Computed: true, Description: "Whether every outbound connection is blocked."},
					"allowed_domains": stringSet("Domains workloads can reach over TLS."),
					"denied_domains":  stringSet("Domains workloads cannot reach."),
					"allowed_cidrs":   stringSet("IPv4 CIDR ranges workloads can reach."),
					"denied_cidrs":    stringSet("IPv4 CIDR ranges workloads cannot reach."),
				},
			},
			"authorized_workload": schema.SetNestedAttribute{
				Computed:    true,
				Description: "The projects whose workloads of the given types can use the Perimeter.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"project_id":     schema.StringAttribute{Computed: true, Description: "The ID of the project. Null when `all_projects` is true."},
						"all_projects":   schema.BoolAttribute{Computed: true, Description: "Whether every project in the team is authorized."},
						"workload_types": stringSet("The workload types that can use the Perimeter."),
						"enforced":       schema.BoolAttribute{Computed: true, Description: "Whether the Perimeter is enforced for these workload types in every project of the team."},
					},
				},
			},
			"default_route": schema.SingleNestedAttribute{
				Computed:    true,
				Description: "Where allowed traffic leaves Vercel's network when no `route` matches.",
				Attributes: map[string]schema.Attribute{
					"type":                   schema.StringAttribute{Computed: true, Description: "The route type. One of `direct_internet` or `secure_compute`."},
					"secure_compute_network": perimeterDataSourceNetworks("The Secure Compute networks traffic routes through."),
				},
			},
			"route": schema.SetNestedAttribute{
				Computed:    true,
				Description: "Routes for traffic matching specific domains or CIDR ranges. Routes have no order: CIDR rules are evaluated before domain rules, and within each kind the most specific match wins.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"domains":                stringSet("Domains matched against the TLS SNI or HTTP Host."),
						"cidrs":                  stringSet("IPv4 CIDR ranges matched."),
						"type":                   schema.StringAttribute{Computed: true, Description: "Where matching traffic goes. One of `default`, `direct_internet`, or `secure_compute`."},
						"secure_compute_network": perimeterDataSourceNetworks("The Secure Compute networks matching traffic routes through."),
					},
				},
			},
		},
	}
}

func (d *perimeterDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config perimeterDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	idOrName := config.ID.ValueString()
	if idOrName == "" {
		idOrName = config.Name.ValueString()
	}

	out, err := d.client.GetPerimeter(ctx, client.GetPerimeterRequest{TeamID: config.TeamID.ValueString(), IDOrName: idOrName})
	if err != nil {
		resp.Diagnostics.AddError("Error reading Perimeter", "Could not read Perimeter "+idOrName+": "+perimeterAPIErrorDetail(err))
		return
	}
	if !config.Name.IsNull() && out.Metadata.Name != config.Name.ValueString() {
		resp.Diagnostics.AddAttributeError(
			path.Root("name"),
			"Perimeter was renamed",
			fmt.Sprintf("%q is a former name of Perimeter %s, which is now named %q. Look it up by its current name or ID.", config.Name.ValueString(), out.Metadata.ID, out.Metadata.Name),
		)
		return
	}

	result, diags := toPerimeterDataSourceModel(ctx, out)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, result)...)
}

func toPerimeterDataSourceModel(ctx context.Context, p client.Perimeter) (perimeterDataSourceModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	cfg := perimeterConfigFromAPI(p)
	out := perimeterDataSourceModel{
		ID:      types.StringValue(p.Metadata.ID),
		TeamID:  toTeamID(p.Metadata.OwnerID),
		Name:    types.StringValue(p.Metadata.Name),
		Version: types.Int64Value(p.Metadata.Version),
	}
	var d diag.Diagnostics
	out.Policy, d = perimeterPolicyValue(ctx, cfg, types.ObjectNull(perimeterPolicyAttrTypes), true)
	diags.Append(d...)
	out.AuthorizedWorkloads, d = perimeterWorkloadsValue(ctx, cfg, types.SetNull(perimeterWorkloadObjectType), true)
	diags.Append(d...)
	out.DefaultRoute, d = perimeterDefaultRouteValue(ctx, cfg, types.ObjectNull(perimeterDefaultRouteAttrTypes), true)
	diags.Append(d...)
	out.Routes, d = perimeterRoutesValue(ctx, cfg, types.SetNull(perimeterRouteObjectType), true)
	diags.Append(d...)
	return out, diags
}
