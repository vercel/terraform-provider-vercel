package vercel

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// globalConfigSchemaResource shares the Edge Config implementation, including its optional framework interfaces.
type globalConfigSchemaResource struct{ edgeConfigSchemaResource }

func newGlobalConfigSchemaResource() resource.Resource {
	return &globalConfigSchemaResource{}
}

func (r *globalConfigSchemaResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_global_config_schema"
}

func (r *globalConfigSchemaResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	r.edgeConfigSchemaResource.Schema(ctx, req, resp)
	resp.Schema.Description = "Global Config alias for `vercel_edge_config_schema`. Both names use the same attributes and behavior; existing Edge Config configurations remain supported.\n\nTo rename an existing resource without recreating it, use a `moved` block (Terraform 1.8 or later):\n\n```terraform\nmoved {\n  from = vercel_edge_config_schema.example\n  to   = vercel_global_config_schema.example\n}\n```"
}

func (r *globalConfigSchemaResource) MoveState(ctx context.Context) []resource.StateMover {
	return globalConfigStateMover(ctx, "vercel_edge_config_schema", &r.edgeConfigSchemaResource)
}
