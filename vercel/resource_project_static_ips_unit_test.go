package vercel

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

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

func TestProjectStaticIPsConfigValidation(t *testing.T) {
	ctx := context.Background()
	server := providerserver.NewProtocol6(New())()
	schemas, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	typ := schemas.ResourceSchemas["vercel_project_static_ips"].ValueType().(tftypes.Object)
	for _, tc := range []struct {
		name    string
		regions types.Set
		builds  bool
		invalid bool
	}{
		{name: "single region", regions: staticIPsTestRegions("iad1"), builds: true},
		{name: "multiple regions", regions: staticIPsTestRegions("iad1", "sfo1")},
		{name: "unknown regions", regions: types.SetUnknown(types.StringType)},
		{name: "unknown element", regions: types.SetValueMust(types.StringType, []attr.Value{types.StringUnknown()})},
		{name: "null element", regions: types.SetValueMust(types.StringType, []attr.Value{types.StringNull()}), invalid: true},
		{name: "empty region", regions: staticIPsTestRegions(""), invalid: true},
		{name: "whitespace", regions: staticIPsTestRegions("iad "), invalid: true},
		{name: "long region", regions: staticIPsTestRegions("invalid"), invalid: true},
		{name: "empty set", regions: staticIPsTestRegions(), invalid: true},
		{name: "too many regions", regions: staticIPsTestRegions("iad1", "sfo1", "cle1", "lhr1"), invalid: true},
		{name: "builds in multiple regions", regions: staticIPsTestRegions("iad1", "sfo1"), builds: true, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fields := make(map[string]tftypes.Value, len(typ.AttributeTypes))
			for name, fieldType := range typ.AttributeTypes {
				fields[name] = tftypes.NewValue(fieldType, nil)
			}
			fields["project_id"] = tftypes.NewValue(tftypes.String, "prj_123")
			fields["builds"] = tftypes.NewValue(tftypes.Bool, tc.builds)
			regions, err := tc.regions.ToTerraformValue(ctx)
			if err != nil {
				t.Fatal(err)
			}
			fields["regions"] = regions
			config, err := tfprotov6.NewDynamicValue(typ, tftypes.NewValue(typ, fields))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := server.ValidateResourceConfig(ctx, &tfprotov6.ValidateResourceConfigRequest{TypeName: "vercel_project_static_ips", Config: &config})
			if err != nil {
				t.Fatal(err)
			}
			invalid := false
			for _, d := range resp.Diagnostics {
				invalid = invalid || d.Severity == tfprotov6.DiagnosticSeverityError
			}
			if invalid != tc.invalid {
				t.Fatalf("invalid = %v, want %v: %v", invalid, tc.invalid, resp.Diagnostics)
			}
		})
	}
}

func TestProjectStaticIPsReadFailures(t *testing.T) {
	for _, tc := range []struct {
		name           string
		networkStatus  int
		disabled       bool
		projectMissing bool
		wantError      bool
		wantWarning    bool
		wantRemoved    bool
	}{
		{name: "missing network", networkStatus: http.StatusNotFound, wantWarning: true},
		{name: "forbidden network", networkStatus: http.StatusForbidden, wantError: true},
		{name: "disabled with missing network", networkStatus: http.StatusNotFound, disabled: true, wantRemoved: true},
		{name: "missing project", projectMissing: true, wantRemoved: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, c := newProjectStaticIPsTestAPI(t)
			a.projects["prj_123"] = &staticIPsTestProject{enabled: !tc.disabled, regions: []string{"iad1"}, builds: true}
			a.networkStatus = tc.networkStatus
			if tc.projectMissing {
				delete(a.projects, "prj_123")
			}
			ctx := context.Background()
			r := &projectStaticIPsResource{client: c}
			var schema resource.SchemaResponse
			r.Schema(ctx, resource.SchemaRequest{}, &schema)
			state := tfsdk.State{Schema: schema.Schema}
			prior, diags := responseToProjectStaticIPs(client.ProjectStaticIPs{TeamID: "team_123", ProjectID: "prj_123", Builds: true, Regions: []string{"iad1"}, IPAddresses: map[string][]string{"iad1": {"203.0.113.1"}}})
			if diags.HasError() {
				t.Fatal(diags)
			}
			if diags := state.Set(ctx, prior); diags.HasError() {
				t.Fatal(diags)
			}
			resp := resource.ReadResponse{State: state}
			r.Read(ctx, resource.ReadRequest{State: state}, &resp)
			if resp.Diagnostics.HasError() != tc.wantError || (len(resp.Diagnostics.Warnings()) > 0) != tc.wantWarning {
				t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
			}
			if tc.wantRemoved {
				if !resp.State.Raw.IsNull() {
					t.Fatal("resource was not removed from state")
				}
			} else if !resp.State.Raw.Equal(state.Raw) {
				t.Fatal("read failure changed the last known state")
			}
		})
	}
}
