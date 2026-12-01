package vercel

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

func TestProjectFailoverReadback(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		want           types.Bool
	}{
		{"missing stays null", `{}`, types.BoolNull()},
		{"older response", `{"serverlessFunctionZeroConfigFailover":true}`, types.BoolValue(true)},
		{"modern explicit false beats legacy", `{"resourceConfig":{"functionZeroConfigFailover":false},"serverlessFunctionZeroConfigFailover":true}`, types.BoolValue(false)},
		{"inherited ignores legacy placeholder", `{"resourceConfig":{},"serverlessFunctionZeroConfigFailover":false,"defaultResourceConfig":{"functionZeroConfigFailover":true}}`, types.BoolNull()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var response client.ProjectResponse
			if err := json.Unmarshal([]byte(tc.response), &response); err != nil {
				t.Fatal(err)
			}
			state, err := convertResponseToProject(context.Background(), response, nullProject, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !state.FunctionFailover.Equal(tc.want) {
				t.Errorf("function_failover = %s, want %s", state.FunctionFailover, tc.want)
			}
		})
	}
}
