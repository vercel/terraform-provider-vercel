package vercel

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestProjectStaticIPsDataSource(t *testing.T) {
	for _, tc := range []struct {
		name    string
		team    string
		enabled bool
		builds  bool
		regions []string
	}{
		{name: "provider team", enabled: true, regions: []string{"iad1"}},
		{name: "explicit team", team: "team_override", enabled: true, regions: []string{"iad1"}},
		{name: "disabled"},
		{name: "multiple regions with builds", enabled: true, builds: true, regions: []string{"iad1", "sfo1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, c := newProjectStaticIPsTestAPI(t)
			a.projects["prj_123"] = &staticIPsTestProject{enabled: tc.enabled, regions: tc.regions, builds: tc.builds}
			teamConfig := ""
			if tc.team != "" {
				a.expectedTeam = tc.team
				teamConfig = fmt.Sprintf("team_id = %q", tc.team)
			}
			config := fmt.Sprintf(`data "vercel_project_static_ips" "test" {
 project_id = "prj_123"
 %s
}`, teamConfig)
			const name = "data.vercel_project_static_ips.test"
			checks := []tfresource.TestCheckFunc{
				tfresource.TestCheckResourceAttr(name, "id", "prj_123"),
				tfresource.TestCheckResourceAttr(name, "team_id", a.expectedTeam),
				tfresource.TestCheckResourceAttr(name, "enabled", fmt.Sprint(tc.enabled)),
				tfresource.TestCheckResourceAttr(name, "builds", fmt.Sprint(tc.builds)),
				tfresource.TestCheckResourceAttr(name, "regions.#", fmt.Sprint(len(tc.regions))),
				tfresource.TestCheckResourceAttr(name, "ip_addresses.%", fmt.Sprint(len(tc.regions))),
			}
			for _, region := range tc.regions {
				checks = append(checks, tfresource.TestCheckResourceAttr(name, "ip_addresses."+region+".0", "203.0.113.1"))
			}
			tfresource.UnitTest(t, tfresource.TestCase{
				ProtoV6ProviderFactories: projectStaticIPsTestFactories(c),
				Steps:                    []tfresource.TestStep{{Config: config, Check: tfresource.ComposeTestCheckFunc(checks...)}},
				CheckDestroy: func(*terraform.State) error {
					a.mu.Lock()
					defer a.mu.Unlock()
					if a.mutations != 0 {
						return fmt.Errorf("data source made %d API mutations", a.mutations)
					}
					return nil
				},
			})
		})
	}
}

func TestProjectStaticIPsDataSourceReadErrors(t *testing.T) {
	for _, tc := range []struct {
		name          string
		projectID     string
		networkStatus int
	}{
		{name: "missing project", projectID: "prj_missing"},
		{name: "missing network", projectID: "prj_123", networkStatus: http.StatusNotFound},
		{name: "forbidden network", projectID: "prj_123", networkStatus: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, c := newProjectStaticIPsTestAPI(t)
			a.projects["prj_123"] = &staticIPsTestProject{enabled: true, regions: []string{"iad1"}}
			a.networkStatus = tc.networkStatus
			ctx := context.Background()
			d := &projectStaticIPsDataSource{client: c}
			var schema datasource.SchemaResponse
			d.Schema(ctx, datasource.SchemaRequest{}, &schema)
			typ := schema.Schema.Type().TerraformType(ctx).(tftypes.Object)
			fields := make(map[string]tftypes.Value, len(typ.AttributeTypes))
			for name, fieldType := range typ.AttributeTypes {
				fields[name] = tftypes.NewValue(fieldType, nil)
			}
			fields["project_id"] = tftypes.NewValue(tftypes.String, tc.projectID)
			config := tfsdk.Config{Schema: schema.Schema, Raw: tftypes.NewValue(typ, fields)}
			resp := datasource.ReadResponse{State: tfsdk.State{Schema: schema.Schema}}
			d.Read(ctx, datasource.ReadRequest{Config: config}, &resp)
			if !resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
				t.Fatalf("read should fail without returning incomplete IPs: %v", resp.Diagnostics)
			}
		})
	}
}
