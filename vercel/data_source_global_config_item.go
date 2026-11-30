package vercel

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
)

// globalConfigItemDataSource shares the Edge Config implementation, including its optional framework interfaces.
type globalConfigItemDataSource struct{ edgeConfigItemDataSource }

func newGlobalConfigItemDataSource() datasource.DataSource {
	return &globalConfigItemDataSource{}
}

func (r *globalConfigItemDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_global_config_item"
}

func (r *globalConfigItemDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	r.edgeConfigItemDataSource.Schema(ctx, req, resp)
	resp.Schema.Description = "Global Config alias for `vercel_edge_config_item`. Both names use the same attributes and behavior; existing Edge Config configurations remain supported."
}
