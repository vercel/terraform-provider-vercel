package vercel

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
)

// globalConfigTokenDataSource shares the Edge Config implementation, including its optional framework interfaces.
type globalConfigTokenDataSource struct{ edgeConfigTokenDataSource }

func newGlobalConfigTokenDataSource() datasource.DataSource {
	return &globalConfigTokenDataSource{}
}

func (r *globalConfigTokenDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_global_config_token"
}

func (r *globalConfigTokenDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	r.edgeConfigTokenDataSource.Schema(ctx, req, resp)
	resp.Schema.Description = "Global Config alias for `vercel_edge_config_token`. Both names use the same attributes and behavior; existing Edge Config configurations remain supported. The store ID attribute remains `edge_config_id`."
}
