package provider

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func setOf(t *testing.T, vals ...string) types.Set {
	t.Helper()
	s, diags := types.SetValueFrom(context.Background(), types.StringType, vals)
	if diags.HasError() {
		t.Fatalf("building set: %v", diags)
	}
	return s
}

func baseRole(t *testing.T) secretBackendRoleModel {
	return secretBackendRoleModel{
		Backend:          types.StringValue("pdbmux"),
		Name:             types.StringValue("janitor"),
		Operations:       setOf(t, "deactivate"),
		Backends:         setOf(t, "pdb-a"),
		CertnamePatterns: setOf(t, "*.example.com"),
		Label:            types.StringNull(),
		TTL:              types.Int64Value(900),
		MaxTTL:           types.Int64Null(),
	}
}

func sortedStrings(v interface{}) []string {
	s := slices.Clone(toStringSlice(v))
	slices.Sort(s)
	return s
}

func TestRoleDataSendsEveryField(t *testing.T) {
	m := baseRole(t)
	m.Backends = setOf(t, "b2", "b1")
	data, diags := roleData(context.Background(), m)
	if diags.HasError() {
		t.Fatalf("roleData: %v", diags)
	}
	if got := sortedStrings(data["operations"]); !slices.Equal(got, []string{"deactivate"}) {
		t.Errorf("operations = %v", got)
	}
	if got := sortedStrings(data["backends"]); !slices.Equal(got, []string{"b1", "b2"}) {
		t.Errorf("backends = %v", got)
	}
	if got := sortedStrings(data["certname_patterns"]); !slices.Equal(got, []string{"*.example.com"}) {
		t.Errorf("certname_patterns = %v", got)
	}
	if data["ttl"] != int64(900) {
		t.Errorf("ttl = %v, want 900", data["ttl"])
	}
	if data["max_ttl"] != int64(0) {
		t.Errorf("max_ttl = %v, want 0 so a removed max_ttl is cleared", data["max_ttl"])
	}
	if data["label"] != "" {
		t.Errorf("label = %v, want \"\" so a removed label is cleared", data["label"])
	}
}

func TestApplyRoleDataMapsEngineResponse(t *testing.T) {
	role := map[string]interface{}{
		"operations":        []interface{}{"clean", "deactivate"},
		"backends":          []interface{}{"b1", "b2"},
		"certname_patterns": []interface{}{"*.example.com"},
		"label":             "decomm",
		"ttl":               json.Number("60"),
		"max_ttl":           json.Number("86400"),
	}
	m := baseRole(t)
	if diags := applyRoleData(&m, role); diags.HasError() {
		t.Fatalf("applyRoleData: %v", diags)
	}
	if !m.Operations.Equal(setOf(t, "deactivate", "clean")) {
		t.Errorf("operations = %v", m.Operations)
	}
	if !m.Backends.Equal(setOf(t, "b2", "b1")) {
		t.Errorf("backends = %v", m.Backends)
	}
	if !m.CertnamePatterns.Equal(setOf(t, "*.example.com")) {
		t.Errorf("certname_patterns = %v", m.CertnamePatterns)
	}
	if m.Label.ValueString() != "decomm" {
		t.Errorf("label = %v", m.Label)
	}
	if m.TTL.ValueInt64() != 60 || m.MaxTTL.ValueInt64() != 86400 {
		t.Errorf("ttl/max_ttl = %d/%d, want 60/86400", m.TTL.ValueInt64(), m.MaxTTL.ValueInt64())
	}
}

func TestApplyRoleDataEmptyOptionalsStayNull(t *testing.T) {
	role := map[string]interface{}{
		"operations": []interface{}{"deactivate"},
		"label":      "",
		"ttl":        json.Number("900"),
		"max_ttl":    json.Number("0"),
	}
	m := baseRole(t)
	if diags := applyRoleData(&m, role); diags.HasError() {
		t.Fatalf("applyRoleData: %v", diags)
	}
	if !m.Label.IsNull() || !m.MaxTTL.IsNull() {
		t.Errorf("label/max_ttl = %v/%v, want null", m.Label, m.MaxTTL)
	}
}

func TestApplyRoleDataShowsDrift(t *testing.T) {
	role := map[string]interface{}{
		"operations": []interface{}{"deactivate"},
		"backends":   []interface{}{},
		"label":      "",
		"ttl":        json.Number("0"),
	}
	m := baseRole(t)
	m.Label = types.StringValue("was-set")
	if diags := applyRoleData(&m, role); diags.HasError() {
		t.Fatalf("applyRoleData: %v", diags)
	}
	if m.Backends.IsNull() || len(m.Backends.Elements()) != 0 {
		t.Errorf("backends = %v, want an empty set", m.Backends)
	}
	if m.Label.IsNull() || m.Label.ValueString() != "" {
		t.Errorf("label = %v, want \"\"", m.Label)
	}
	if m.TTL.IsNull() || m.TTL.ValueInt64() != 0 {
		t.Errorf("ttl = %v, want 0", m.TTL)
	}
}

func roleSchema(t *testing.T) schema.Schema {
	t.Helper()
	var resp resource.SchemaResponse
	NewSecretBackendRoleResource().Schema(context.Background(), resource.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("schema: %v", resp.Diagnostics)
	}
	return resp.Schema
}

func validateSetAttr(t *testing.T, name string, values []string) bool {
	t.Helper()
	attr, ok := roleSchema(t).Attributes[name].(schema.SetAttribute)
	if !ok {
		t.Fatalf("%s should be a schema.SetAttribute", name)
	}
	if !attr.IsRequired() {
		t.Errorf("%s should be required", name)
	}
	req := validator.SetRequest{Path: path.Root(name), ConfigValue: setOf(t, values...)}
	var resp validator.SetResponse
	for _, v := range attr.Validators {
		v.ValidateSet(context.Background(), req, &resp)
	}
	return resp.Diagnostics.HasError()
}

func TestRoleSchemaSetValidation(t *testing.T) {
	for _, tc := range []struct {
		attr    string
		values  []string
		wantErr bool
	}{
		{"operations", []string{"deactivate", "delete", "ca-clean", "clean"}, false},
		{"operations", []string{"deactivate", "purge"}, true},
		{"operations", []string{"DELETE"}, true},
		{"operations", []string{}, true},
		{"backends", []string{"pdb-a", "pdb-b"}, false},
		{"backends", []string{}, true},
		{"backends", []string{""}, true},
		{"backends", []string{" pdb-a"}, true},
		{"certname_patterns", []string{"*", "web*.example.com", "db[0-9].example.com"}, false},
		{"certname_patterns", []string{}, true},
		{"certname_patterns", []string{"*.Example.com"}, true},
		{"certname_patterns", []string{"a/b"}, true},
		{"certname_patterns", []string{"web[.example.com"}, true},
		{"certname_patterns", []string{" *.example.com"}, true},
	} {
		t.Run(tc.attr+"/"+strings.Join(tc.values, ","), func(t *testing.T) {
			if got := validateSetAttr(t, tc.attr, tc.values); got != tc.wantErr {
				t.Errorf("validation error = %v, want %v", got, tc.wantErr)
			}
		})
	}
}

func TestRoleSchemaRequiredTTL(t *testing.T) {
	s := roleSchema(t)
	if ttl, ok := s.Attributes["ttl"].(schema.Int64Attribute); !ok || !ttl.IsRequired() {
		t.Errorf("ttl should be a required int64")
	}
	if maxTTL, ok := s.Attributes["max_ttl"].(schema.Int64Attribute); !ok || !maxTTL.IsOptional() {
		t.Errorf("max_ttl should be an optional int64")
	}
	if label, ok := s.Attributes["label"].(schema.StringAttribute); !ok || !label.IsOptional() {
		t.Errorf("label should be an optional string")
	}
}

func TestCheckRoleName(t *testing.T) {
	for name, wantErr := range map[string]bool{
		"decomm":       false,
		"decomm-ci.v2": false,
		"a":            false,
		"Decomm":       true,
		"-decomm":      true,
		"de comm":      true,
		"a/b":          true,
	} {
		if got := checkRoleName(name) != nil; got != wantErr {
			t.Errorf("checkRoleName(%q) error = %v, want %v", name, got, wantErr)
		}
	}
}

func TestCheckLabel(t *testing.T) {
	for label, wantErr := range map[string]bool{
		"decomm by ci":           false,
		strings.Repeat("x", 256): false,
		strings.Repeat("x", 257): true,
		"tab\there":              true,
		" padded":                true,
	} {
		if got := checkLabel(label) != nil; got != wantErr {
			t.Errorf("checkLabel(%q) error = %v, want %v", label, got, wantErr)
		}
	}
}

func TestCleanSafePattern(t *testing.T) {
	for p, want := range map[string]bool{
		"web01.example.com":   true,
		"*.example.com":       true,
		"web*.example.com":    true,
		"*.ci.example.com":    true,
		"db[0-9].example.com": true,
		"x?.y.z.example":      true,
		"*":                   false,
		"*.*":                 false,
		"*.com":               false,
		"web*":                false,
		"*example.com":        false,
		"*.example..com":      false,
		"*.*.example":         false,
		"web..example.com":    false,
		"db[0-9]":             false,
		"*.EXAMPLE.com":       false,
		"*.y.z.example":       true,
		"[a-z].y.z.example":   true,
	} {
		if got := cleanSafePattern(p); got != want {
			t.Errorf("cleanSafePattern(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestCheckCertnamePattern(t *testing.T) {
	for p, wantErr := range map[string]bool{
		"*":                    false,
		"web01.example.com":    false,
		"db[0-9].example.com":  false,
		"db[!a-c]_x.example":   false,
		"db[^a-c].example":     false,
		`web\*.example.com`:    false,
		"web?.example-1.com":   false,
		"Web.example.com":      true,
		"web/01":               true,
		"web 01":               true,
		"web@example.com":      true,
		"web01.example.com:80": true,
		"db[0-9.example.com":   true,
		"":                     true,
	} {
		if got := checkCertnamePattern(p) != nil; got != wantErr {
			t.Errorf("checkCertnamePattern(%q) error = %v, want %v", p, got, wantErr)
		}
	}
}

func validateRoleConfig(t *testing.T, m secretBackendRoleModel) resource.ValidateConfigResponse {
	t.Helper()
	ctx := context.Background()
	r := &secretBackendRoleResource{}
	sch, typ := schemaOf(t, r)
	state := tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}
	if d := state.Set(ctx, m); d.HasError() {
		t.Fatalf("state.Set: %v", d)
	}
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: sch.Schema, Raw: state.Raw}}, &resp)
	return resp
}

func TestRoleValidateConfig(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mutate  func(*secretBackendRoleModel)
		wantErr bool
	}{
		{name: "deactivate anything", mutate: func(m *secretBackendRoleModel) { m.CertnamePatterns = setOf(t, "*") }},
		{name: "clean scoped", mutate: func(m *secretBackendRoleModel) {
			m.Operations = setOf(t, "deactivate", "clean")
			m.CertnamePatterns = setOf(t, "*.ci.example.com", "web01.example.com")
		}},
		{name: "clean too broad", wantErr: true, mutate: func(m *secretBackendRoleModel) {
			m.Operations = setOf(t, "ca-clean")
			m.CertnamePatterns = setOf(t, "*.example.com", "*.com")
		}},
		{name: "clean unknown patterns", mutate: func(m *secretBackendRoleModel) {
			m.Operations = setOf(t, "clean")
			m.CertnamePatterns = types.SetUnknown(types.StringType)
		}},
		{name: "ttl within max", mutate: func(m *secretBackendRoleModel) { m.MaxTTL = types.Int64Value(900) }},
		{name: "ttl above max", wantErr: true, mutate: func(m *secretBackendRoleModel) { m.MaxTTL = types.Int64Value(60) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := baseRole(t)
			tc.mutate(&m)
			resp := validateRoleConfig(t, m)
			if got := resp.Diagnostics.HasError(); got != tc.wantErr {
				t.Errorf("error = %v, want %v (%v)", got, tc.wantErr, resp.Diagnostics)
			}
		})
	}
}
