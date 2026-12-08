package vercel

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type projectPreviewFeedbackPlanModifier struct {
	otherAttribute string
}

func (projectPreviewFeedbackPlanModifier) Description(context.Context) string {
	return "Preserves observed preview feedback unless its other attribute is configured."
}

func (m projectPreviewFeedbackPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m projectPreviewFeedbackPlanModifier) PlanModifyBool(ctx context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if !req.ConfigValue.IsNull() || !req.PlanValue.IsUnknown() {
		return
	}

	otherPath := path.Root(m.otherAttribute)
	var configured types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, otherPath, &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if configured.IsNull() {
		boolplanmodifier.UseStateForUnknown().PlanModifyBool(ctx, req, resp)
		return
	}

	// Use the counterpart's planned value so lifecycle ignore_changes still applies.
	var planned types.Bool
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, otherPath, &planned)...)
	if !resp.Diagnostics.HasError() {
		resp.PlanValue = planned
	}
}

type projectProductionBranchPlanModifier struct{}

func (projectProductionBranchPlanModifier) Description(context.Context) string {
	return "Preserves the production branch only while the Git repository is unchanged."
}

func (m projectProductionBranchPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (projectProductionBranchPlanModifier) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.State.Raw.IsNull() || req.StateValue.IsNull() || !req.ConfigValue.IsNull() || !req.PlanValue.IsUnknown() {
		return
	}
	// The link API supplies the new repository's default branch on relink.
	for _, field := range []string{"type", "repo"} {
		sibling := req.Path.ParentPath().AtName(field)
		var before, after types.String
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, sibling, &before)...)
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, sibling, &after)...)
		if resp.Diagnostics.HasError() || after.IsUnknown() || !before.Equal(after) {
			return
		}
	}
	stringplanmodifier.UseNonNullStateForUnknown().PlanModifyString(ctx, req, resp)
}

func (*projectResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	legacyPath := path.Root("serverless_function_region")
	configPath := path.Root("resource_config")
	var configuredRegion, plannedRegion types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, legacyPath, &configuredRegion)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, legacyPath, &plannedRegion)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if configuredRegion.IsNull() {
		// The deprecated alias is null on read unless it is configured.
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, legacyPath, types.StringNull())...)
		return
	}
	if plannedRegion.IsNull() || plannedRegion.IsUnknown() {
		return
	}

	var configuredConfig, plannedConfig types.Object
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, configPath, &configuredConfig)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, configPath, &plannedConfig)...)
	if resp.Diagnostics.HasError() || configuredConfig.IsUnknown() ||
		(!configuredConfig.IsNull() && !configuredConfig.Attributes()["function_default_regions"].IsNull()) {
		return
	}

	// Both names write the same API field. When the deprecated name is used,
	// give the modern set the same planned region, keeping unrelated values as planned.
	attributes := plannedConfig.Attributes()
	if plannedConfig.IsNull() || plannedConfig.IsUnknown() {
		attributes = map[string]attr.Value{
			"function_default_cpu_type": types.StringUnknown(),
			"function_default_timeout":  types.Int64Unknown(),
			"fluid":                     types.BoolUnknown(),
		}
	}
	attributes["function_default_regions"] = types.SetValueMust(types.StringType, []attr.Value{plannedRegion})
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, configPath, types.ObjectValueMust(resourceConfigAttrType.AttrTypes, attributes))...)
}

type projectAuthenticationPlanModifier struct{}

func (projectAuthenticationPlanModifier) Description(context.Context) string {
	return "Preserves observed authentication settings unless their management is delegated."
}

func (m projectAuthenticationPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (projectAuthenticationPlanModifier) PlanModifyObject(ctx context.Context, req planmodifier.ObjectRequest, resp *planmodifier.ObjectResponse) {
	var managed types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("manage_deployment_protection"), &managed)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A standalone resource can change authentication during the same apply.
	// Keep the framework's unknown value instead of promising the previous scope.
	if managed.IsUnknown() || managed.Equal(types.BoolValue(false)) {
		return
	}
	objectplanmodifier.UseNonNullStateForUnknown().PlanModifyObject(ctx, req, resp)
}
