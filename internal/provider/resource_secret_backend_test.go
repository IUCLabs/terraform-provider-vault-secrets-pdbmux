package provider

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func TestBackendConfigData(t *testing.T) {
	r := &secretBackendResource{}

	m := secretBackendModel{
		BaseURL:               types.StringValue("https://pdbmux.example.com"),
		AdminToken:            types.StringValue("pdbmux_secret"),
		RequestTimeoutSeconds: types.Int64Value(15),
		CACert:                types.StringNull(),
		AllowInsecureHTTP:     types.BoolValue(true),
		MaxTokenTTL:           types.Int64Value(3600),
	}
	data := r.configData(m)
	if data["allow_insecure_http"] != true || data["max_token_ttl"] != int64(3600) {
		t.Errorf("allow_insecure_http/max_token_ttl = %v/%v", data["allow_insecure_http"], data["max_token_ttl"])
	}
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

func TestCheckBaseURL(t *testing.T) {
	for _, tc := range []struct {
		url      string
		insecure bool
		wantErr  bool
	}{
		{url: "https://pdbmux.example.com"},
		{url: "https://pdbmux.example.com:8443/"},
		{url: "http://pdbmux.example.com", wantErr: true},
		{url: "http://pdbmux.example.com", insecure: true},
		{url: "https://pdbmux.example.com", insecure: true},
		{url: "ftp://pdbmux.example.com", insecure: true, wantErr: true},
		{url: "pdbmux.example.com", wantErr: true},
		{url: "https://", wantErr: true},
		{url: "https://bad host\x7f", wantErr: true},
	} {
		if got := checkBaseURL(tc.url, tc.insecure) != nil; got != tc.wantErr {
			t.Errorf("checkBaseURL(%q, %v) error = %v, want %v", tc.url, tc.insecure, got, tc.wantErr)
		}
	}
}

func testCertPEM(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test-ca"},
		NotBefore:    time.Now(),
		NotAfter:     time.Now().Add(time.Hour),
		IsCA:         true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestCheckCACert(t *testing.T) {
	if err := checkCACert(testCertPEM(t)); err != nil {
		t.Errorf("valid PEM refused: %v", err)
	}
	for _, s := range []string{"-----BEGIN CERTIFICATE-----", "not a cert"} {
		if checkCACert(s) == nil {
			t.Errorf("checkCACert(%q) accepted", s)
		}
	}
}

func TestBackendValidateConfig(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mutate  func(*secretBackendModel)
		wantErr bool
	}{
		{name: "https", mutate: func(*secretBackendModel) {}},
		{name: "http refused", wantErr: true, mutate: func(m *secretBackendModel) {
			m.BaseURL = types.StringValue("http://pdbmux.example.com")
		}},
		{name: "http allowed", mutate: func(m *secretBackendModel) {
			m.BaseURL = types.StringValue("http://pdbmux.example.com")
			m.AllowInsecureHTTP = types.BoolValue(true)
		}},
		{name: "http with allow unset", wantErr: true, mutate: func(m *secretBackendModel) {
			m.BaseURL = types.StringValue("http://pdbmux.example.com")
			m.AllowInsecureHTTP = types.BoolNull()
		}},
		{name: "allow unknown defers", mutate: func(m *secretBackendModel) {
			m.BaseURL = types.StringValue("http://pdbmux.example.com")
			m.AllowInsecureHTTP = types.BoolUnknown()
		}},
		{name: "unknown base_url", mutate: func(m *secretBackendModel) { m.BaseURL = types.StringUnknown() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			r := &secretBackendResource{}
			sch, typ := schemaOf(t, r)
			m := backendModel()
			tc.mutate(&m)
			state := tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}
			if d := state.Set(ctx, m); d.HasError() {
				t.Fatalf("state.Set: %v", d)
			}
			var resp resource.ValidateConfigResponse
			r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: sch.Schema, Raw: state.Raw}}, &resp)
			if got := resp.Diagnostics.HasError(); got != tc.wantErr {
				t.Errorf("error = %v, want %v (%v)", got, tc.wantErr, resp.Diagnostics)
			}
		})
	}
}

func TestCheckMountPath(t *testing.T) {
	for _, tc := range []struct {
		in      string
		wantErr bool
	}{
		{"pdbmux", false},
		{"team/pdbmux", false},
		{"", true},
		{"pdbmux/", true},
		{"/pdbmux", true},
		{"/", true},
	} {
		if err := checkMountPath(tc.in); (err != nil) != tc.wantErr {
			t.Errorf("checkMountPath(%q) = %v, wantErr %v", tc.in, err, tc.wantErr)
		}
	}
}

func TestBackendLeaseTTLValidators(t *testing.T) {
	r := &secretBackendResource{}
	sch, _ := schemaOf(t, r)
	for _, attr := range []string{"default_lease_ttl_seconds", "max_lease_ttl_seconds"} {
		for _, tc := range []struct {
			v       int64
			wantErr bool
		}{{0, false}, {3600, false}, {-1, true}} {
			a := sch.Schema.Attributes[attr].(schema.Int64Attribute)
			var resp validator.Int64Response
			for _, v := range a.Validators {
				v.ValidateInt64(context.Background(), validator.Int64Request{Path: path.Root(attr), ConfigValue: types.Int64Value(tc.v)}, &resp)
			}
			if resp.Diagnostics.HasError() != tc.wantErr {
				t.Errorf("%s=%d: error = %v, want %v", attr, tc.v, resp.Diagnostics.HasError(), tc.wantErr)
			}
		}
	}
}
