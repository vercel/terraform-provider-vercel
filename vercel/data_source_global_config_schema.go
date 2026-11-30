package vercel

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
)

// globalConfigSchemaDataSource shares the Edge Config implementation, including its optional framework interfaces.
type globalConfigSchemaDataSource struct{ edgeConfigSchemaDataSource }

func newGlobalConfigSchemaDataSource() datasource.DataSource {
	return &globalConfigSchemaDataSource{}
}

func (r *globalConfigSchemaDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_global_config_schema"
}

func (r *globalConfigSchemaDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	r.edgeConfigSchemaDataSource.Schema(ctx, req, resp)
	resp.Schema.Description = "Global Config alias for `vercel_edge_config_schema`. Both names use the same attributes and behavior; existing Edge Config configurations remain supported."
}
