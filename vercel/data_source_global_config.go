package vercel

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
)

// globalConfigDataSource shares the Edge Config implementation, including its optional framework interfaces.
type globalConfigDataSource struct{ edgeConfigDataSource }

func newGlobalConfigDataSource() datasource.DataSource {
	return &globalConfigDataSource{}
}

func (r *globalConfigDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_global_config"
}

func (r *globalConfigDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	r.edgeConfigDataSource.Schema(ctx, req, resp)
	resp.Schema.Description = "Global Config alias for `vercel_edge_config`. Both names use the same attributes and behavior; existing Edge Config configurations remain supported."
}
