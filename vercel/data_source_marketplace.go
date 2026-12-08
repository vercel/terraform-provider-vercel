package vercel

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

type marketplaceDataSource[T any] struct {
	client            *client.Client
	name, description string
	attributes        map[string]schema.Attribute
	read              func(context.Context, *client.Client, string, *T, *datasource.ReadResponse) error
}

func (d *marketplaceDataSource[T]) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.name
}
func (d *marketplaceDataSource[T]) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{Description: d.description, Attributes: d.attributes}
}
func (d *marketplaceDataSource[T]) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	var ok bool
	d.client, ok = req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("Expected *client.Client, got %T", req.ProviderData))
	}
}
func (d *marketplaceDataSource[T]) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var v T
	resp.Diagnostics.Append(req.Config.Get(ctx, &v)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var team types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("team_id"), &team)...)
	if resp.Diagnostics.HasError() {
		return
	}
	teamID := d.client.TeamID(team.ValueString())
	if teamID == "" {
		resp.Diagnostics.AddError("Vercel team required", "Set team_id or configure a team on the provider.")
		return
	}
	if err := d.read(ctx, d.client, teamID, &v, resp); err != nil {
		resp.Diagnostics.AddError("Error reading "+d.name, err.Error())
		return
	}
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &v)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("team_id"), types.StringValue(teamID))...)
	}
}

func newMarketplaceIntegrationDataSource() datasource.DataSource {
	return &marketplaceDataSource[marketplaceIntegrationData]{
		name: "marketplace_integration", description: "Looks up a Marketplace listing by its slug. This does not install the integration.",
		attributes: map[string]schema.Attribute{
			"slug":         schema.StringAttribute{Required: true, Description: "The slug shown in the Marketplace listing URL.", Validators: []validator.String{stringvalidator.LengthAtLeast(1)}},
			"id":           schema.StringAttribute{Computed: true, Description: "The integration ID."},
			"name":         schema.StringAttribute{Computed: true, Description: "The display name."},
			"native":       schema.BoolAttribute{Computed: true, Description: "Whether the listing offers native Marketplace products."},
			"external":     schema.BoolAttribute{Computed: true, Description: "Whether the listing supports an external account installation."},
			"policy_ur_ls": schema.MapAttribute{Computed: true, ElementType: types.StringType, Description: "The Marketplace addendum and any partner policy links to review before installation."},
			"team_id":      schema.StringAttribute{Optional: true, Computed: true, Description: "The Vercel team ID. Defaults to the team configured on the provider."},
		}, read: readMarketplaceIntegration,
	}
}

type marketplaceIntegrationData struct {
	Slug       types.String `tfsdk:"slug"`
	ID         types.String `tfsdk:"id"`
	Name       types.String `tfsdk:"name"`
	Native     types.Bool   `tfsdk:"native"`
	External   types.Bool   `tfsdk:"external"`
	PolicyURLs types.Map    `tfsdk:"policy_ur_ls"`
	TeamID     types.String `tfsdk:"team_id"`
}

func readMarketplaceIntegration(ctx context.Context, c *client.Client, teamID string, v *marketplaceIntegrationData, resp *datasource.ReadResponse) error {

	item, err := c.GetMarketplaceIntegration(ctx, v.Slug.ValueString(), teamID)
	if err != nil {
		return err
	}
	v.ID, v.Name = types.StringValue(item.ID), types.StringValue(item.Name)
	v.Native, v.External = types.BoolValue(item.IsMarketplace), types.BoolValue(item.IsExternal)
	policyURLs, d := types.MapValueFrom(ctx, types.StringType, marketplacePolicyURLs(item))
	resp.Diagnostics.Append(d...)
	v.PolicyURLs = policyURLs
	return nil
}

func newMarketplaceInstallationDataSource() datasource.DataSource {
	return &marketplaceDataSource[marketplaceInstallationData]{
		name: "marketplace_installation", description: "Looks up a completed installation on your Vercel team. Use this after installing an integration in the Marketplace, including apps that require browser authorization.",
		attributes: map[string]schema.Attribute{
			"installation_id":   schema.StringAttribute{Optional: true, Description: "The installation ID, starting with icfg_. Specify this or slug.", Validators: []validator.String{stringvalidator.ExactlyOneOf(path.MatchRoot("slug"))}},
			"slug":              schema.StringAttribute{Optional: true, Description: "The integration slug. If more than one installation matches, specify installation_id instead."},
			"id":                schema.StringAttribute{Computed: true, Description: "The installation ID. Use this with vercel_integration_project_access."},
			"integration_id":    schema.StringAttribute{Computed: true, Description: "The Marketplace listing ID."},
			"installation_type": schema.StringAttribute{Computed: true, Description: "Either marketplace or external."},
			"project_selection": schema.StringAttribute{Computed: true, Description: "Whether the installation has access to all or selected projects."},
			"team_id":           schema.StringAttribute{Optional: true, Computed: true, Description: "The Vercel team ID. Defaults to the team configured on the provider."},
		}, read: readMarketplaceInstallation,
	}
}

type marketplaceInstallationData struct {
	InstallationID   types.String `tfsdk:"installation_id"`
	Slug             types.String `tfsdk:"slug"`
	ID               types.String `tfsdk:"id"`
	IntegrationID    types.String `tfsdk:"integration_id"`
	InstallationType types.String `tfsdk:"installation_type"`
	ProjectSelection types.String `tfsdk:"project_selection"`
	TeamID           types.String `tfsdk:"team_id"`
}

func readMarketplaceInstallation(ctx context.Context, c *client.Client, teamID string, v *marketplaceInstallationData, resp *datasource.ReadResponse) error {

	var installation client.MarketplaceInstallation
	if id := v.InstallationID.ValueString(); id != "" {
		item, err := c.GetMarketplaceInstallation(ctx, id, teamID)
		if err != nil {
			return err
		}
		installation = item
	} else if slug := v.Slug.ValueString(); slug != "" {
		items, err := c.ListMarketplaceInstallations(ctx, slug, teamID)
		if err != nil {
			return err
		}
		for _, item := range items {
			if !item.Active() {
				continue
			}
			if installation.ID != "" {
				return fmt.Errorf("multiple active installations match %q; specify installation_id", slug)
			}
			installation = item
		}
	}
	if !installation.Active() {
		return fmt.Errorf("no active installation found on team %s", teamID)
	}
	v.ID, v.IntegrationID = types.StringValue(installation.ID), types.StringValue(installation.IntegrationID)
	kind := installation.InstallationType
	if kind == "" {
		kind = "external"
	}
	v.InstallationType = types.StringValue(kind)
	v.ProjectSelection = types.StringValue(installation.ProjectSelection)
	return nil
}

func newMarketplaceProductDataSource() datasource.DataSource {
	return &marketplaceDataSource[marketplaceProductData]{
		name: "marketplace_product", description: "Looks up a product offered by an installed Marketplace integration, including its metadata schema. Provide plan_metadata_json to look up billing plans for a specific configuration.",
		attributes: map[string]schema.Attribute{
			"installation_id":      schema.StringAttribute{Required: true, Description: "The ID of the team installation.", Validators: []validator.String{stringvalidator.LengthAtLeast(1)}},
			"product":              schema.StringAttribute{Required: true, Description: "The product slug or ID.", Validators: []validator.String{stringvalidator.LengthAtLeast(1)}},
			"plan_metadata_json":   schema.StringAttribute{Optional: true, Description: "The JSON object to send when looking up plans. Pass jsonencode({}) to request plans without metadata."},
			"id":                   schema.StringAttribute{Computed: true, Description: "The product ID."},
			"slug":                 schema.StringAttribute{Computed: true, Description: "The product slug."},
			"name":                 schema.StringAttribute{Computed: true, Description: "The product name."},
			"metadata_schema_json": schema.StringAttribute{Computed: true, Description: "The product metadata schema as JSON."},
			"billing_plans":        schema.MapAttribute{Computed: true, ElementType: types.StringType, Description: "Available billing plans as a map of plan IDs to names. Empty unless plan_metadata_json is set."},
			"team_id":              schema.StringAttribute{Optional: true, Computed: true, Description: "The Vercel team ID. Defaults to the team configured on the provider."},
		}, read: readMarketplaceProduct,
	}
}

type marketplaceProductData struct {
	InstallationID     types.String `tfsdk:"installation_id"`
	Product            types.String `tfsdk:"product"`
	PlanMetadataJSON   types.String `tfsdk:"plan_metadata_json"`
	ID                 types.String `tfsdk:"id"`
	Slug               types.String `tfsdk:"slug"`
	Name               types.String `tfsdk:"name"`
	MetadataSchemaJSON types.String `tfsdk:"metadata_schema_json"`
	BillingPlans       types.Map    `tfsdk:"billing_plans"`
	TeamID             types.String `tfsdk:"team_id"`
}

func readMarketplaceProduct(ctx context.Context, c *client.Client, teamID string, v *marketplaceProductData, resp *datasource.ReadResponse) error {

	installationID := v.InstallationID.ValueString()
	items, err := c.ListMarketplaceProducts(ctx, installationID, teamID)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.ID != v.Product.ValueString() && item.Slug != v.Product.ValueString() {
			continue
		}
		v.ID, v.Slug, v.Name = types.StringValue(item.ID), types.StringValue(item.Slug), types.StringValue(item.Name)
		if len(item.MetadataSchema) > 0 && string(item.MetadataSchema) != "null" {
			v.MetadataSchemaJSON = types.StringValue(string(item.MetadataSchema))
		}
		plans := map[string]string{}
		if !v.PlanMetadataJSON.IsNull() {
			metadata := v.PlanMetadataJSON.ValueString()
			var fields map[string]json.RawMessage
			if err := json.Unmarshal([]byte(metadata), &fields); err != nil || fields == nil {
				return fmt.Errorf("plan_metadata_json must be a JSON object")
			}
			installation, err := c.GetMarketplaceInstallation(ctx, installationID, teamID)
			if err != nil {
				return err
			}
			available, err := c.ListMarketplacePlans(ctx, installation.IntegrationID, installationID, item.ID, teamID, metadata)
			if err != nil {
				return err
			}
			for _, plan := range available {
				if !plan.Disabled {
					plans[plan.ID] = plan.Name
				}
			}
		}
		billingPlans, d := types.MapValueFrom(ctx, types.StringType, plans)
		resp.Diagnostics.Append(d...)
		v.BillingPlans = billingPlans
		return nil
	}
	return fmt.Errorf("product %q not found on installation %s", v.Product.ValueString(), installationID)
}

func newMarketplaceResourceDataSource() datasource.DataSource {
	return &marketplaceDataSource[marketplaceResourceData]{
		name: "marketplace_resource", description: "Looks up an existing Marketplace product resource, such as a database, without managing it or reading its credentials. For an installed app, use vercel_marketplace_installation instead.",
		attributes: map[string]schema.Attribute{
			"resource_id":     schema.StringAttribute{Optional: true, Description: "The ID of the existing product resource. Specify this or name.", Validators: []validator.String{stringvalidator.ExactlyOneOf(path.MatchRoot("name"))}},
			"name":            schema.StringAttribute{Optional: true, Computed: true, Description: "The resource name. Set with installation_id to look up by name, or read it from the resource found by ID."},
			"installation_id": schema.StringAttribute{Optional: true, Computed: true, Description: "The team installation that owns the resource. Required when looking up by name."},
			"id":              schema.StringAttribute{Computed: true, Description: "The resource ID. Use it to connect the resource to a project."},
			"product_id":      schema.StringAttribute{Computed: true, Description: "The Marketplace product ID."},
			"product_slug":    schema.StringAttribute{Computed: true, Description: "The Marketplace product slug."},
			"team_id":         schema.StringAttribute{Optional: true, Computed: true, Description: "The Vercel team ID. Defaults to the team configured on the provider."},
		}, read: readMarketplaceResource,
	}
}

type marketplaceResourceData struct {
	ResourceID     types.String `tfsdk:"resource_id"`
	Name           types.String `tfsdk:"name"`
	InstallationID types.String `tfsdk:"installation_id"`
	ID             types.String `tfsdk:"id"`
	ProductID      types.String `tfsdk:"product_id"`
	ProductSlug    types.String `tfsdk:"product_slug"`
	TeamID         types.String `tfsdk:"team_id"`
}

func readMarketplaceResource(ctx context.Context, c *client.Client, teamID string, v *marketplaceResourceData, resp *datasource.ReadResponse) error {

	var found client.MarketplaceResource
	if id := v.ResourceID.ValueString(); id != "" {
		item, err := c.GetMarketplaceResource(ctx, id, teamID)
		if err != nil {
			return err
		}
		found = item
	} else {
		if v.InstallationID.ValueString() == "" {
			return fmt.Errorf("installation_id is required when looking up a resource by name")
		}
		items, err := c.ListMarketplaceResources(ctx, v.InstallationID.ValueString(), teamID)
		if err != nil {
			return err
		}
		for _, item := range items {
			if item.Type != "integration" || item.Name != v.Name.ValueString() {
				continue
			}
			if found.ID != "" {
				return fmt.Errorf("multiple resources match %q; specify resource_id", v.Name.ValueString())
			}
			found = item
		}
	}
	if found.ID == "" {
		return fmt.Errorf("no Marketplace resource found on team %s", teamID)
	}
	if id := v.InstallationID.ValueString(); id != "" && found.Product.InstallationID != id {
		return fmt.Errorf("resource %s does not belong to installation %s", found.ID, id)
	}
	v.ID, v.Name = types.StringValue(found.ID), types.StringValue(found.Name)
	v.ProductID, v.ProductSlug = types.StringValue(found.Product.ID), types.StringValue(found.Product.Slug)
	v.InstallationID = types.StringValue(found.Product.InstallationID)
	return nil
}
