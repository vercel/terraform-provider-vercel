package vercel

import (
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/vercel/terraform-provider-vercel/v5/client"
)

func TestCreateDNSRecordRequestMXPriority(t *testing.T) {
	for _, tc := range []struct {
		name       string
		recordType string
		priority   types.Int64
		want       string
	}{
		{"zero", "MX", types.Int64Value(0), "0"},
		{"positive", "MX", types.Int64Value(10), "10"},
		{"unset", "TXT", types.Int64Null(), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := DNSRecord{Type: types.StringValue(tc.recordType), MXPriority: tc.priority}
			body, err := json.Marshal(record.toCreateDNSRecordRequest())
			if err != nil {
				t.Fatal(err)
			}

			var fields map[string]json.RawMessage
			if err := json.Unmarshal(body, &fields); err != nil {
				t.Fatal(err)
			}
			if got := string(fields["mxPriority"]); got != tc.want {
				t.Errorf("mxPriority = %q, want %q (request: %s)", got, tc.want, body)
			}
		})
	}
}

func TestHTTPSRecordResponsePreservesParams(t *testing.T) {
	for _, tc := range []struct {
		name   string
		value  string
		params types.String
	}{
		{"omitted", "1 example.com.", types.StringNull()},
		{"empty", "1 example.com. ", types.StringValue("")},
		{"spaces", "1 example.com.  alpn=h2  port=8443 ", types.StringValue(" alpn=h2  port=8443 ")},
		{"only spaces", "1 example.com.   ", types.StringValue("  ")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			planned := types.ObjectValueMust(httpsAttrType.AttrTypes, map[string]attr.Value{
				"priority": types.Int64Value(1),
				"target":   types.StringValue("Example.COM"),
				"params":   tc.params,
			})
			got, err := convertResponseToDNSRecord(client.DNSRecord{RecordType: "HTTPS", Value: tc.value}, types.StringNull(), types.ObjectNull(srvAttrType.AttrTypes), planned)
			if err != nil {
				t.Fatal(err)
			}
			if !got.HTTPS.Equal(planned) {
				t.Fatalf("HTTPS = %s, want %s", got.HTTPS, planned)
			}
			if !got.Value.IsNull() || !got.SRV.IsNull() {
				t.Fatal("HTTPS records must leave value and srv null")
			}
		})
	}
}
