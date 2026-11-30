package vercel

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// globalConfigItemResource shares the Edge Config implementation, including its optional framework interfaces.
type globalConfigItemResource struct{ edgeConfigItemResource }

func newGlobalConfigItemResource() resource.Resource {
	return &globalConfigItemResource{}
}

func (r *globalConfigItemResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_global_config_item"
}

func (r *globalConfigItemResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	r.edgeConfigItemResource.Schema(ctx, req, resp)
	resp.Schema.Description = "Global Config alias for `vercel_edge_config_item`. Both names use the same attributes and behavior; existing Edge Config configurations remain supported. The store ID attribute remains `edge_config_id`.\n\nTo rename an existing resource without recreating it, use a `moved` block (Terraform 1.8 or later):\n\n```terraform\nmoved {\n  from = vercel_edge_config_item.example\n  to   = vercel_global_config_item.example\n}\n```"
}

func (r *globalConfigItemResource) MoveState(ctx context.Context) []resource.StateMover {
	return globalConfigStateMover(ctx, "vercel_edge_config_item", &r.edgeConfigItemResource)
}
