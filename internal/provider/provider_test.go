// Copyright IBM Corp. 2021, 2026
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"euronodes": providerserver.NewProtocol6WithError(New("test")()),
}

// configure runs Configure with an empty provider block.
func configure(t *testing.T) *provider.ConfigureResponse {
	t.Helper()
	ctx := context.Background()
	p := New("test")()
	var s provider.SchemaResponse
	p.Schema(ctx, provider.SchemaRequest{}, &s)
	raw := tftypes.NewValue(s.Schema.Type().TerraformType(ctx), map[string]tftypes.Value{
		"api_key":  tftypes.NewValue(tftypes.String, nil),
		"endpoint": tftypes.NewValue(tftypes.String, nil),
	})
	resp := &provider.ConfigureResponse{}
	p.Configure(ctx, provider.ConfigureRequest{Config: tfsdk.Config{Schema: s.Schema, Raw: raw}}, resp)
	return resp
}

func TestProvider_missingAPIKey(t *testing.T) {
	t.Setenv("EURONODES_API_KEY", "")
	d := configure(t).Diagnostics
	if !d.HasError() || !d.Contains(d.Errors()[0]) {
		t.Fatal("expected an error")
	}
	withPath, ok := d.Errors()[0].(interface{ Path() path.Path })
	if !ok || !withPath.Path().Equal(path.Root("api_key")) {
		t.Fatalf("error not on api_key: %v", d)
	}
}

func TestProvider_envAPIKey(t *testing.T) {
	t.Setenv("EURONODES_API_KEY", "k")
	resp := configure(t)
	if resp.Diagnostics.HasError() || resp.ResourceData == nil {
		t.Fatalf("diagnostics: %v", resp.Diagnostics)
	}
}
