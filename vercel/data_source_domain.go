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
	_ datasource.DataSource              = &domainDataSource{}
	_ datasource.DataSourceWithConfigure = &domainDataSource{}
)

func newDomainDataSource() datasource.DataSource {
	return &domainDataSource{}
}

type domainDataSource struct {
	client *client.Client
}

func (d *domainDataSource) Metadata(ctx context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_domain"
}

func (d *domainDataSource) Configure(ctx context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Data Source Configure Type",
			fmt.Sprintf("Expected *client.Client, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}

	d.client = client
}

// Schema returns the schema information for a domain data source.
func (d *domainDataSource) Schema(_ context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Looks up an apex domain on a Vercel account or team without managing it. For project-specific DNS recommendations and configuration status, use `vercel_domain_config`.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				Description: "The lowercase apex domain name, such as `example.com`. Use Punycode for internationalized names.",
				Validators:  domainNameValidators,
				Required:    true,
			},
			"team_id": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The ID of the team the domain exists under. Required when configuring a team resource if a default team has not been set in the provider.",
			},
			"zone": schema.BoolAttribute{
				Description: "Whether a DNS zone has been created for the domain on Vercel.",
				Computed:    true,
			},
			"id": schema.StringAttribute{
				Description: "The unique identifier of the domain.",
				Computed:    true,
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

func (d *domainDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config domainModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	out, err := d.client.GetDomain(ctx, config.Name.ValueString(), config.TeamID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error reading domain", err.Error())
		return
	}
	resp.Diagnostics.Append(setDomainState(ctx, &resp.State, out)...)
}
