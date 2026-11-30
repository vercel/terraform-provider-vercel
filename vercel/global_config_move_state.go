package vercel

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// Alias schemas are identical, so moving a resource only changes its Terraform address.
func globalConfigStateMover(ctx context.Context, sourceType string, source resource.Resource) []resource.StateMover {
	sourceSchema := schemaOf(ctx, source)
	return []resource.StateMover{{
		SourceSchema: sourceSchema,
		StateMover: func(_ context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
			if req.SourceTypeName != sourceType ||
				!strings.HasSuffix(req.SourceProviderAddress, "/vercel/vercel") ||
				req.SourceSchemaVersion != sourceSchema.Version {
				return
			}
			if req.SourceState == nil {
				resp.Diagnostics.AddError("Unable to move Edge Config state", "The source state could not be decoded using the Edge Config schema.")
				return
			}
			resp.TargetState.Raw = req.SourceState.Raw
			resp.TargetPrivate = req.SourcePrivate
		},
	}}
}
