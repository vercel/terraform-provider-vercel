package vercel

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

var (
	_ datasource.DataSource              = &projectStaticIPsDataSource{}
	_ datasource.DataSourceWithConfigure = &projectStaticIPsDataSource{}
)

func newProjectStaticIPsDataSource() datasource.DataSource {
	return &projectStaticIPsDataSource{}
}

type projectStaticIPsDataSource struct {
	client *client.Client
}

type projectStaticIPsDataSourceModel struct {
	ID          types.String `tfsdk:"id"`
	ProjectID   types.String `tfsdk:"project_id"`
	TeamID      types.String `tfsdk:"team_id"`
	Enabled     types.Bool   `tfsdk:"enabled"`
	Regions     types.Set    `tfsdk:"regions"`
	Builds      types.Bool   `tfsdk:"builds"`
	IPAddresses types.Map    `tfsdk:"ip_addresses"`
}

func (d *projectStaticIPsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project_static_ips"
}

func (d *projectStaticIPsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	var ok bool
	d.client, ok = req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Data Source Configure Type", fmt.Sprintf("Expected *client.Client, got: %T. Please report this issue to the provider developers.", req.ProviderData))
	}
}

func (d *projectStaticIPsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: `Reads a project's Static IPs settings and egress IP addresses. Use this data source to allowlist IPs for a project whose Static IPs are managed through the dashboard or another Terraform workspace.

The enabled attribute reports whether the project has opted in to Static IPs. Projects with Static IPs disabled are returned with enabled set to false. All linked networks must be readable to return their egress IP addresses.`,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "The unique identifier of the project.",
			},
			"project_id": schema.StringAttribute{
				Required:    true,
				Description: "The ID of the Project to read Static IPs for.",
			},
			"team_id": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The ID of the team the Project exists under. Required when reading a team project if a default team has not been set in the provider.",
			},
			"enabled": schema.BoolAttribute{
				Computed:    true,
				Description: "Whether the project has opted in to Static IPs.",
			},
			"regions": schema.SetAttribute{
				Computed:    true,
				ElementType: types.StringType,
				Description: "The regions with active Static IPs connections.",
			},
			"builds": schema.BoolAttribute{
				Computed:    true,
				Description: "Whether builds use Static IPs.",
			},
			"ip_addresses": schema.MapAttribute{
				Computed:    true,
				ElementType: types.ListType{ElemType: types.StringType},
				Description: "The egress IP addresses of the project, keyed by region.",
			},
		},
	}
}

func (d *projectStaticIPsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config projectStaticIPsDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	out, err := d.client.GetProjectStaticIPs(ctx, config.ProjectID.ValueString(), config.TeamID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error reading Project Static IPs", fmt.Sprintf("Could not get Project Static IPs %s %s, unexpected error: %s", config.TeamID.ValueString(), config.ProjectID.ValueString(), err))
		return
	}
	regions, diags := types.SetValueFrom(ctx, types.StringType, out.Regions)
	resp.Diagnostics.Append(diags...)
	ips, diags := types.MapValueFrom(ctx, types.ListType{ElemType: types.StringType}, out.IPAddresses)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	result := projectStaticIPsDataSourceModel{
		ID:          types.StringValue(out.ProjectID),
		ProjectID:   types.StringValue(out.ProjectID),
		TeamID:      toTeamID(out.TeamID),
		Enabled:     types.BoolValue(out.Enabled),
		Regions:     regions,
		Builds:      types.BoolValue(out.Builds),
		IPAddresses: ips,
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, result)...)
}
