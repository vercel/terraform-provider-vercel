package vercel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

func TestGlobalConfigAliasSchemas(t *testing.T) {
	ctx := context.Background()
	server := providerserver.NewProtocol6(New())()
	response, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, diagnostic := range response.Diagnostics {
		if diagnostic.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatal(diagnostic)
		}
	}
	for kind, schemas := range map[string]map[string]*tfprotov6.Schema{
		"resource": response.ResourceSchemas, "data source": response.DataSourceSchemas,
	} {
		for _, suffix := range []string{"", "_item", "_schema", "_token"} {
			t.Run(kind+suffix, func(t *testing.T) {
				old, alias := schemas["vercel_edge_config"+suffix], schemas["vercel_global_config"+suffix]
				if old == nil || alias == nil {
					t.Fatal("both names must be registered")
				}
				// Only the top-level documentation should differ; attribute types and sensitivity must match.
				alias.Block.Description = old.Block.Description
				if !reflect.DeepEqual(old, alias) {
					t.Fatal("alias schema differs from Edge Config schema")
				}
			})
		}
	}
}

func TestGlobalConfigAliasesRetainOptionalInterfaces(t *testing.T) {
	for _, r := range []resource.Resource{newGlobalConfigResource(), newGlobalConfigItemResource(), newGlobalConfigSchemaResource(), newGlobalConfigTokenResource()} {
		if _, ok := r.(resource.ResourceWithConfigure); !ok {
			t.Errorf("%T lost Configure", r)
		}
		if _, ok := r.(resource.ResourceWithImportState); !ok {
			t.Errorf("%T lost ImportState", r)
		}
	}
	item, ok := newGlobalConfigItemResource().(resource.ResourceWithConfigValidators)
	if !ok || len(item.ConfigValidators(context.Background())) == 0 {
		t.Fatal("item alias lost its value/value_json validator")
	}
}

func TestGlobalConfigMoveState(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		suffix         string
		source, target resource.Resource
		model          any
	}{
		{"", newEdgeConfigResource(), newGlobalConfigResource(), EdgeConfig{
			ID: types.StringValue("ecfg_123"), Name: types.StringValue("example"), TeamID: types.StringValue("team_123"),
		}},
		{"_item", newEdgeConfigItemResource(), newGlobalConfigItemResource(), EdgeConfigItem{
			ID: types.StringValue("ecfg_123/flag"), EdgeConfigID: types.StringValue("ecfg_123"), TeamID: types.StringValue("team_123"),
			Key: types.StringValue("flag"), Value: types.StringNull(), ValueJSON: types.DynamicValue(types.BoolValue(true)),
		}},
		{"_schema", newEdgeConfigSchemaResource(), newGlobalConfigSchemaResource(), EdgeConfigSchema{
			ID: types.StringValue("ecfg_123"), TeamID: types.StringValue("team_123"), Definition: types.StringValue(`{"type":"object"}`),
		}},
		{"_token", newEdgeConfigTokenResource(), newGlobalConfigTokenResource(), EdgeConfigToken{
			ID: types.StringValue("token_123"), EdgeConfigID: types.StringValue("ecfg_123"), TeamID: types.StringValue("team_123"),
			Label: types.StringValue("example"), Token: types.StringValue("secret"), ConnectionString: types.StringValue("https://edge-config.vercel.com/ecfg_123?token=secret"),
		}},
	} {
		t.Run(tc.suffix, func(t *testing.T) {
			source := tfsdk.State{Schema: *schemaOf(ctx, tc.source)}
			if diags := source.Set(ctx, tc.model); diags.HasError() {
				t.Fatal(diags)
			}
			mover := tc.target.(resource.ResourceWithMoveState).MoveState(ctx)[0]
			for _, address := range []string{"registry.terraform.io/vercel/vercel", "mirror.example.com/vercel/vercel"} {
				response := resource.MoveStateResponse{TargetState: tfsdk.State{Schema: *schemaOf(ctx, tc.target)}}
				mover.StateMover(ctx, resource.MoveStateRequest{
					SourceState: &source, SourceTypeName: "vercel_edge_config" + tc.suffix, SourceProviderAddress: address,
				}, &response)
				if response.Diagnostics.HasError() {
					t.Fatal(response.Diagnostics)
				}
				if !response.TargetState.Raw.Equal(source.Raw) {
					t.Fatal("move changed the resource state")
				}
			}
			for _, request := range []resource.MoveStateRequest{
				{SourceTypeName: "vercel_project", SourceProviderAddress: "registry.terraform.io/vercel/vercel"},
				{SourceTypeName: "vercel_edge_config" + tc.suffix, SourceProviderAddress: "registry.terraform.io/other/vercel"},
				{SourceTypeName: "vercel_edge_config" + tc.suffix, SourceProviderAddress: "registry.terraform.io/vercel/vercel", SourceSchemaVersion: 1},
			} {
				response := resource.MoveStateResponse{TargetState: tfsdk.State{Schema: *schemaOf(ctx, tc.target)}}
				mover.StateMover(ctx, request, &response)
				if response.Diagnostics.HasError() || !response.TargetState.Raw.IsNull() {
					t.Fatal("accepted an unrelated source or unsupported schema version")
				}
			}
		})
	}
}

func TestGlobalConfigMovedBlock(t *testing.T) {
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "vercel")
	var mu sync.Mutex
	creates, deletes := 0, 0
	config := client.EdgeConfig{ID: "ecfg_123", TeamID: "team_123"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("teamId") != "team_123" {
			t.Errorf("unexpected team: %s", r.URL)
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/edge-config":
			creates++
			if err := json.NewDecoder(r.Body).Decode(&config); err != nil {
				t.Error(err)
			}
		case "GET /v1/edge-config/ecfg_123":
		case "DELETE /v1/edge-config/ecfg_123":
			deletes++
			fmt.Fprint(w, `{}`)
			return
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			http.Error(w, "unexpected request", 400)
			return
		}
		_ = json.NewEncoder(w).Encode(config)
	}))
	t.Cleanup(server.Close)
	factories := map[string]func() (tfprotov6.ProviderServer, error){"vercel": providerserver.NewProtocol6WithError(&customAlertMockProvider{
		Provider: New(), client: client.New("TOKEN").WithBaseURL(server.URL).WithTeam(client.Team{ID: "team_123"}),
	})}
	providerConfig := `
terraform {
  required_providers {
    vercel = { source = "vercel/vercel" }
  }
}
`
	renamed := providerConfig + `
moved {
  from = vercel_edge_config.example
  to   = vercel_global_config.example
}
resource "vercel_global_config" "example" { name = "example" }
data "vercel_global_config" "example" { id = vercel_global_config.example.id }
`
	tfresource.UnitTest(t, tfresource.TestCase{ProtoV6ProviderFactories: factories, Steps: []tfresource.TestStep{
		{Config: providerConfig + `resource "vercel_edge_config" "example" { name = "example" }`},
		{Config: renamed, Check: tfresource.ComposeTestCheckFunc(
			tfresource.TestCheckResourceAttr("vercel_global_config.example", "id", "ecfg_123"),
			tfresource.TestCheckResourceAttr("data.vercel_global_config.example", "name", "example"),
		)},
		{ResourceName: "vercel_global_config.example", ImportState: true, ImportStateId: "team_123/ecfg_123", ImportStateVerify: true},
	}})
	mu.Lock()
	defer mu.Unlock()
	if creates != 1 || deletes != 1 {
		t.Fatalf("creates = %d, deletes = %d; want one initial create and one final cleanup", creates, deletes)
	}
}

func TestGlobalConfigItemMovePreservesNestedJSON(t *testing.T) {
	ctx := context.Background()
	raw := &tfprotov6.RawState{JSON: []byte(`{
        "id": "ecfg_123/flags", "edge_config_id": "ecfg_123", "team_id": "team_123", "key": "flags", "value": null,
        "value_json": {"type": ["object", {"enabled": "bool", "nested": ["object", {"count": "number"}]}], "value": {"enabled": true, "nested": {"count": 2}}}
    }`)}
	server := providerserver.NewProtocol6(New())()
	response, err := server.MoveResourceState(ctx, &tfprotov6.MoveResourceStateRequest{
		SourceProviderAddress: "registry.terraform.io/vercel/vercel",
		SourceTypeName:        "vercel_edge_config_item", TargetTypeName: "vercel_global_config_item", SourceState: raw,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, diagnostic := range response.Diagnostics {
		if diagnostic.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatal(diagnostic)
		}
	}
	if response.TargetState == nil {
		t.Fatal("move returned no state")
	}
	schema := schemaOf(ctx, newGlobalConfigItemResource())
	expected, err := raw.Unmarshal(schema.Type().TerraformType(ctx))
	if err != nil {
		t.Fatal(err)
	}
	actual, err := response.TargetState.Unmarshal(schema.Type().TerraformType(ctx))
	if err != nil {
		t.Fatal(err)
	}
	if !actual.Equal(expected) {
		t.Fatal("move changed the nested JSON value or other item attributes")
	}
}
