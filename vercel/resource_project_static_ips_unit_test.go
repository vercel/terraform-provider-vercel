package vercel

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

func TestResponseToProjectStaticIPs(t *testing.T) {
	result, diags := responseToProjectStaticIPs(client.ProjectStaticIPs{
		TeamID:      "team_123",
		ProjectID:   "prj_123",
		Enabled:     true,
		Builds:      true,
		Regions:     []string{"iad1"},
		IPAddresses: map[string][]string{"iad1": {"203.0.113.1"}},
	})
	if diags.HasError() {
		t.Fatalf("diagnostics = %v", diags)
	}
	if result.ID.ValueString() != "prj_123" || result.TeamID.ValueString() != "team_123" || !result.Builds.ValueBool() {
		t.Fatalf("result = %#v", result)
	}
	if !result.Regions.Equal(types.SetValueMust(types.StringType, []attr.Value{types.StringValue("iad1")})) {
		t.Fatalf("regions = %v", result.Regions)
	}
	ips := map[string][]string{}
	if d := result.IPAddresses.ElementsAs(context.Background(), &ips, false); d.HasError() {
		t.Fatalf("ElementsAs() = %v", d)
	}
	if len(ips["iad1"]) != 1 || ips["iad1"][0] != "203.0.113.1" {
		t.Fatalf("ip_addresses = %v", ips)
	}
}

func TestProjectStaticIPsResourceSchema(t *testing.T) {
	response := &resource.SchemaResponse{}
	newProjectStaticIPsResource().Schema(context.Background(), resource.SchemaRequest{}, response)
	if response.Diagnostics.HasError() {
		t.Fatalf("Schema() diagnostics = %v", response.Diagnostics)
	}

	if !response.Schema.Attributes["project_id"].IsRequired() || !response.Schema.Attributes["regions"].IsRequired() {
		t.Fatal("project_id and regions must be required")
	}
	if !response.Schema.Attributes["ip_addresses"].IsComputed() || response.Schema.Attributes["ip_addresses"].IsOptional() {
		t.Fatal("ip_addresses must be read-only")
	}
}
