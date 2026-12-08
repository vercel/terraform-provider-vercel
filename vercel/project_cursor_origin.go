package vercel

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

var cursorOriginRepositoryName = regexp.MustCompile(`^[^/\s]+/[^/\s]+$`)

type cursorOriginRepositoryValidator struct{}

func (cursorOriginRepositoryValidator) Description(context.Context) string {
	return "Cursor Origin repositories must be specified as workspace/repository."
}

func (v cursorOriginRepositoryValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v cursorOriginRepositoryValidator) ValidateObject(ctx context.Context, req validator.ObjectRequest, resp *validator.ObjectResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	attrs := req.ConfigValue.Attributes()
	repo := attrs["repo"].(types.String)
	if attrs["type"].(types.String).ValueString() == client.GitProviderCursorOrigin &&
		!repo.IsNull() && !repo.IsUnknown() && !cursorOriginRepositoryName.MatchString(repo.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path.AtName("repo"), "Invalid Cursor Origin Repository", v.Description(ctx))
	}
}
