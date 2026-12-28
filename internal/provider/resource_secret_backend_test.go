package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestBackendConfigData(t *testing.T) {
	r := &secretBackendResource{}

	m := secretBackendModel{
		BaseURL:               types.StringValue("https://pdbmux.example.com"),
		AdminToken:            types.StringValue("pdbmux_secret"),
		RequestTimeoutSeconds: types.Int64Value(15),
		CACert:                types.StringNull(),
	}
	data := r.configData(m)
	if data["base_url"] != "https://pdbmux.example.com" {
		t.Errorf("base_url = %v", data["base_url"])
	}
	if data["admin_token"] != "pdbmux_secret" {
		t.Errorf("admin_token = %v", data["admin_token"])
	}
	if data["request_timeout_seconds"] != int64(15) {
		t.Errorf("request_timeout_seconds = %v, want 15", data["request_timeout_seconds"])
	}
	if data["ca_cert"] != "" {
		t.Errorf("ca_cert = %v, want \"\" when null so a removed cert is cleared", data["ca_cert"])
	}

	m.CACert = types.StringValue("-----BEGIN CERTIFICATE-----")
	data = r.configData(m)
	if data["ca_cert"] != "-----BEGIN CERTIFICATE-----" {
		t.Errorf("ca_cert = %v", data["ca_cert"])
	}
}

func TestLeaseConfig(t *testing.T) {
	m := secretBackendModel{
		DefaultLeaseTTL: types.Int64Value(3600),
		MaxLeaseTTL:     types.Int64Value(0),
	}
	if got := leaseConfig(m, false); got.DefaultLeaseTTL != "3600s" || got.MaxLeaseTTL != "" {
		t.Errorf("mount leaseConfig = %+v, want {3600s, \"\"}", got)
	}
	if got := leaseConfig(m, true); got.DefaultLeaseTTL != "3600s" || got.MaxLeaseTTL != "system" {
		t.Errorf("tune leaseConfig = %+v, want {3600s, system}", got)
	}
	m.DefaultLeaseTTL = types.Int64Null()
	if got := leaseConfig(m, false); got.DefaultLeaseTTL != "" {
		t.Errorf("null default_lease_ttl = %q, want empty", got.DefaultLeaseTTL)
	}
}
