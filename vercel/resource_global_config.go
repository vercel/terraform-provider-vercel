package vercel

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// globalConfigResource shares the Edge Config implementation, including its optional framework interfaces.
type globalConfigResource struct{ edgeConfigResource }

func newGlobalConfigResource() resource.Resource {
	return &globalConfigResource{}
}

func (r *globalConfigResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_global_config"
}

func (r *globalConfigResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	r.edgeConfigResource.Schema(ctx, req, resp)
	resp.Schema.Description = "Global Config alias for `vercel_edge_config`. Both names use the same attributes and behavior; existing Edge Config configurations remain supported.\n\nTo rename an existing resource without recreating it, use a `moved` block (Terraform 1.8 or later):\n\n```terraform\nmoved {\n  from = vercel_edge_config.example\n  to   = vercel_global_config.example\n}\n```"
}

func (r *globalConfigResource) MoveState(ctx context.Context) []resource.StateMover {
	return globalConfigStateMover(ctx, "vercel_edge_config", &r.edgeConfigResource)
}
