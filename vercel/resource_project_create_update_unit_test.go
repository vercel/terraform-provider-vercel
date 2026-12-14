package vercel

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

func TestProjectUpdateAfterCreationOmitsUnsetTrustedSourcesAndOptionsAllowlist(t *testing.T) {
	ctx := context.Background()
	project := projectForUpdateRequestTests()
	project.GitComments = types.ObjectValueMust(gitCommentsAttrTypes, map[string]attr.Value{
		"on_pull_request": types.BoolValue(true),
		"on_commit":       types.BoolValue(false),
	})
	if !project.RequiresUpdateAfterCreation() {
		t.Fatal("RequiresUpdateAfterCreation() = false, want true for configured git_comments")
	}

	fields := updateAfterCreationFields(ctx, t, project)
	for _, key := range []string{"trustedSources", "optionsAllowlist"} {
		if _, ok := fields[key]; ok {
			t.Fatalf("update after creation sent unset %s: %s", key, fields[key])
		}
	}

	project.TrustedSources = trustedSourcesObjectFromResponse(client.TrustedSources{Projects: map[string]client.TrustedSourcesProject{"prj_a": {}}})
	project.OptionsAllowlist = types.ObjectValueMust(optionsAllowlistAttrType.AttrTypes, map[string]attr.Value{
		"paths": types.SetValueMust(optionsAllowlistPathAttrType, []attr.Value{
			types.ObjectValueMust(optionsAllowlistPathAttrType.AttrTypes, map[string]attr.Value{"value": types.StringValue("/api")}),
		}),
	})
	fields = updateAfterCreationFields(ctx, t, project)
	for _, key := range []string{"trustedSources", "optionsAllowlist"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("update after creation omitted configured %s", key)
		}
	}
}

func updateAfterCreationFields(ctx context.Context, t *testing.T, project Project) map[string]json.RawMessage {
	t.Helper()
	request, diags := project.toUpdateProjectRequestAfterCreation(ctx, project.Name.ValueString())
	if diags.HasError() {
		t.Fatalf("toUpdateProjectRequestAfterCreation() returned diagnostics: %v", diags)
	}
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}
