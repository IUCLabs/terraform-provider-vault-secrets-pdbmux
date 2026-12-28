package provider

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func schemaOf(t *testing.T, r resource.Resource) (resource.SchemaResponse, tftypes.Type) {
	t.Helper()
	var resp resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("schema: %v", resp.Diagnostics)
	}
	return resp, resp.Schema.Type().TerraformType(context.Background())
}

func backendModel() secretBackendModel {
	return secretBackendModel{
		Path:                  types.StringValue("pdbmux"),
		Plugin:                types.StringValue(defaultPluginType),
		Description:           types.StringValue("pdbmux engine"),
		DefaultLeaseTTL:       types.Int64Value(300),
		MaxLeaseTTL:           types.Int64Value(0),
		BaseURL:               types.StringValue("https://pdbmux.example.com"),
		AdminToken:            types.StringValue("s3cret"),
		CACert:                types.StringNull(),
		RequestTimeoutSeconds: types.Int64Value(30),
		AllowInsecureHTTP:     types.BoolValue(false),
		MaxTokenTTL:           types.Int64Value(defaultMaxTokenTTL),
	}
}

func TestSecretBackendResourceCRUD(t *testing.T) {
	ctx := context.Background()
	fv, c := newFakeVault(t)
	r := &secretBackendResource{client: c}
	sch, typ := schemaOf(t, r)

	plan := tfsdk.Plan{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}
	if d := plan.Set(ctx, backendModel()); d.HasError() {
		t.Fatalf("plan.Set: %v", d)
	}
	createResp := resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &createResp)
	if createResp.Diagnostics.HasError() {
		t.Fatalf("create: %v", createResp.Diagnostics)
	}
	m := fv.mounts["pdbmux"]
	if m == nil || m.Type != defaultPluginType || m.DefaultLeaseTTL != 300 {
		t.Fatalf("mount = %+v", m)
	}
	cfg := fv.data["pdbmux/config"]
	if cfg["base_url"] != "https://pdbmux.example.com" || cfg["admin_token"] != "s3cret" {
		t.Errorf("config = %v", cfg)
	}
	if cfg["ca_cert"] != "" {
		t.Errorf("ca_cert = %v, want \"\" when null", cfg["ca_cert"])
	}
	if cfg["allow_insecure_http"] != false || cfg["max_token_ttl"] != float64(defaultMaxTokenTTL) {
		t.Errorf("allow_insecure_http/max_token_ttl = %v/%v", cfg["allow_insecure_http"], cfg["max_token_ttl"])
	}

	readResp := resource.ReadResponse{State: createResp.State}
	r.Read(ctx, resource.ReadRequest{State: createResp.State}, &readResp)
	if readResp.Diagnostics.HasError() {
		t.Fatalf("read: %v", readResp.Diagnostics)
	}
	var got secretBackendModel
	readResp.State.Get(ctx, &got)
	if got.AdminToken.ValueString() != "s3cret" {
		t.Errorf("admin_token should be preserved from state, got %q", got.AdminToken.ValueString())
	}
	if got.DefaultLeaseTTL.ValueInt64() != 300 || got.MaxLeaseTTL.ValueInt64() != 0 {
		t.Errorf("lease ttls = %v/%v", got.DefaultLeaseTTL, got.MaxLeaseTTL)
	}
	if got.RequestTimeoutSeconds.ValueInt64() != 30 || got.BaseURL.ValueString() != "https://pdbmux.example.com" {
		t.Errorf("read config = %+v", got)
	}
	if !got.CACert.IsNull() {
		t.Errorf("ca_cert = %v, want null when unset", got.CACert)
	}
	if got.AllowInsecureHTTP.ValueBool() || got.MaxTokenTTL.ValueInt64() != defaultMaxTokenTTL {
		t.Errorf("allow_insecure_http/max_token_ttl = %v/%v", got.AllowInsecureHTTP, got.MaxTokenTTL)
	}

	fv.data["pdbmux/config"]["max_token_ttl"] = 3600
	fv.data["pdbmux/config"]["allow_insecure_http"] = true
	driftResp := resource.ReadResponse{State: readResp.State}
	r.Read(ctx, resource.ReadRequest{State: readResp.State}, &driftResp)
	var drifted secretBackendModel
	driftResp.State.Get(ctx, &drifted)
	if drifted.MaxTokenTTL.ValueInt64() != 3600 || !drifted.AllowInsecureHTTP.ValueBool() {
		t.Errorf("out-of-band change not surfaced: %v/%v", drifted.AllowInsecureHTTP, drifted.MaxTokenTTL)
	}

	updated := backendModel()
	updated.MaxTokenTTL = types.Int64Value(7200)
	updated.DefaultLeaseTTL = types.Int64Value(0)
	updated.BaseURL = types.StringValue("https://pdbmux2.example.com")
	updPlan := tfsdk.Plan{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}
	updPlan.Set(ctx, updated)
	updResp := resource.UpdateResponse{State: readResp.State}
	r.Update(ctx, resource.UpdateRequest{Plan: updPlan, State: readResp.State}, &updResp)
	if updResp.Diagnostics.HasError() {
		t.Fatalf("update: %v", updResp.Diagnostics)
	}
	if len(fv.tunes) != 1 || fv.tunes[0]["default_lease_ttl"] != "system" {
		t.Errorf("tunes = %v, want one tune resetting default_lease_ttl to system", fv.tunes)
	}
	if fv.mounts["pdbmux"].DefaultLeaseTTL != 0 {
		t.Errorf("default lease ttl not reset")
	}
	if fv.data["pdbmux/config"]["max_token_ttl"] != float64(7200) || fv.data["pdbmux/config"]["allow_insecure_http"] != false {
		t.Errorf("max_token_ttl/allow_insecure_http not rewritten: %v", fv.data["pdbmux/config"])
	}
	if fv.data["pdbmux/config"]["base_url"] != "https://pdbmux2.example.com" {
		t.Errorf("config not rewritten: %v", fv.data["pdbmux/config"])
	}

	delResp := resource.DeleteResponse{State: updResp.State}
	r.Delete(ctx, resource.DeleteRequest{State: updResp.State}, &delResp)
	if delResp.Diagnostics.HasError() {
		t.Fatalf("delete: %v", delResp.Diagnostics)
	}
	if _, ok := fv.mounts["pdbmux"]; ok {
		t.Errorf("mount still present after delete")
	}

	goneResp := resource.ReadResponse{State: updResp.State}
	r.Read(ctx, resource.ReadRequest{State: updResp.State}, &goneResp)
	if !goneResp.State.Raw.IsNull() {
		t.Errorf("read after delete should remove resource from state")
	}
}

func TestSecretBackendResourceCreateConflict(t *testing.T) {
	ctx := context.Background()
	fv, c := newFakeVault(t)
	fv.mounts["pdbmux"] = &fakeMount{Type: "kv"}
	r := &secretBackendResource{client: c}
	sch, typ := schemaOf(t, r)
	plan := tfsdk.Plan{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}
	plan.Set(ctx, backendModel())
	resp := resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &resp)
	if !resp.Diagnostics.HasError() || resp.Diagnostics[0].Summary() != "mount path already in use" {
		t.Errorf("diagnostics = %v, want mount path already in use", resp.Diagnostics)
	}
}

func TestSecretBackendRoleResourceCRUD(t *testing.T) {
	ctx := context.Background()
	fv, c := newFakeVault(t)
	r := &secretBackendRoleResource{client: c}
	sch, typ := schemaOf(t, r)

	m := baseRole(t)
	m.Operations = setOf(t, "deactivate", "ca-clean")
	m.Label = types.StringValue("janitor")
	m.MaxTTL = types.Int64Value(3600)

	plan := tfsdk.Plan{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}
	if d := plan.Set(ctx, m); d.HasError() {
		t.Fatalf("plan.Set: %v", d)
	}
	createResp := resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &createResp)
	if createResp.Diagnostics.HasError() {
		t.Fatalf("create: %v", createResp.Diagnostics)
	}
	stored := fv.data["pdbmux/roles/janitor"]
	if stored == nil || len(toStringSlice(stored["operations"])) != 2 || stored["label"] != "janitor" {
		t.Fatalf("stored role = %v", stored)
	}

	var got secretBackendRoleModel
	createResp.State.Get(ctx, &got)
	if !got.Operations.Equal(m.Operations) || !got.Backends.Equal(m.Backends) || !got.CertnamePatterns.Equal(m.CertnamePatterns) {
		t.Errorf("state = %+v", got)
	}
	if got.TTL.ValueInt64() != 900 || got.MaxTTL.ValueInt64() != 3600 || got.Label.ValueString() != "janitor" {
		t.Errorf("state ttl/max_ttl/label = %v/%v/%v", got.TTL, got.MaxTTL, got.Label)
	}

	m.Backends = setOf(t, "pdb-a", "pdb-b")
	m.Label = types.StringNull()
	m.MaxTTL = types.Int64Null()
	updPlan := tfsdk.Plan{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}
	updPlan.Set(ctx, m)
	updResp := resource.UpdateResponse{State: createResp.State}
	r.Update(ctx, resource.UpdateRequest{Plan: updPlan, State: createResp.State}, &updResp)
	if updResp.Diagnostics.HasError() {
		t.Fatalf("update: %v", updResp.Diagnostics)
	}
	stored = fv.data["pdbmux/roles/janitor"]
	if b := sortedStrings(stored["backends"]); len(b) != 2 || b[0] != "pdb-a" || b[1] != "pdb-b" {
		t.Errorf("backends after update = %v", b)
	}
	if stored["label"] != "" || stored["max_ttl"] != float64(0) {
		t.Errorf("label/max_ttl after removal = %v/%v, want cleared", stored["label"], stored["max_ttl"])
	}
	updResp.State.Get(ctx, &got)
	if !got.Label.IsNull() || !got.MaxTTL.IsNull() {
		t.Errorf("state label/max_ttl = %v/%v, want null", got.Label, got.MaxTTL)
	}

	delResp := resource.DeleteResponse{State: updResp.State}
	r.Delete(ctx, resource.DeleteRequest{State: updResp.State}, &delResp)
	if delResp.Diagnostics.HasError() {
		t.Fatalf("delete: %v", delResp.Diagnostics)
	}
	if _, ok := fv.data["pdbmux/roles/janitor"]; ok {
		t.Errorf("role still present after delete")
	}
	goneResp := resource.ReadResponse{State: updResp.State}
	r.Read(ctx, resource.ReadRequest{State: updResp.State}, &goneResp)
	if !goneResp.State.Raw.IsNull() {
		t.Errorf("read after delete should remove resource from state")
	}
}

func TestSecretBackendRoleImportState(t *testing.T) {
	ctx := context.Background()
	r := &secretBackendRoleResource{}
	sch, typ := schemaOf(t, r)
	resp := resource.ImportStateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}}
	r.ImportState(ctx, resource.ImportStateRequest{ID: "team/pdbmux/roles/janitor"}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("import: %v", resp.Diagnostics)
	}
	var got secretBackendRoleModel
	resp.State.Get(ctx, &got)
	if got.Backend.ValueString() != "team/pdbmux" || got.Name.ValueString() != "janitor" {
		t.Errorf("imported = %q/%q", got.Backend.ValueString(), got.Name.ValueString())
	}

	bad := resource.ImportStateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}}
	r.ImportState(ctx, resource.ImportStateRequest{ID: "janitor"}, &bad)
	if !bad.Diagnostics.HasError() {
		t.Errorf("import of malformed ID should fail")
	}
}

func TestSecretBackendResourceCACert(t *testing.T) {
	ctx := context.Background()
	fv, c := newFakeVault(t)
	r := &secretBackendResource{client: c}
	sch, typ := schemaOf(t, r)

	m := backendModel()
	m.CACert = types.StringValue("-----BEGIN CERTIFICATE-----")
	plan := tfsdk.Plan{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}
	plan.Set(ctx, m)
	createResp := resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &createResp)
	if createResp.Diagnostics.HasError() {
		t.Fatalf("create: %v", createResp.Diagnostics)
	}

	fv.data["pdbmux/config"]["ca_cert"] = "-----BEGIN CERTIFICATE-----changed"
	readResp := resource.ReadResponse{State: createResp.State}
	r.Read(ctx, resource.ReadRequest{State: createResp.State}, &readResp)
	var got secretBackendModel
	readResp.State.Get(ctx, &got)
	if got.CACert.ValueString() != "-----BEGIN CERTIFICATE-----changed" {
		t.Errorf("ca_cert = %v, want the engine's value so drift shows", got.CACert)
	}

	m.CACert = types.StringNull()
	updPlan := tfsdk.Plan{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}
	updPlan.Set(ctx, m)
	updResp := resource.UpdateResponse{State: readResp.State}
	r.Update(ctx, resource.UpdateRequest{Plan: updPlan, State: readResp.State}, &updResp)
	if updResp.Diagnostics.HasError() {
		t.Fatalf("update: %v", updResp.Diagnostics)
	}
	if fv.data["pdbmux/config"]["ca_cert"] != "" {
		t.Errorf("ca_cert = %v, want \"\" after removal", fv.data["pdbmux/config"]["ca_cert"])
	}
}

func TestSecretBackendResourceConfigRemovedOutOfBand(t *testing.T) {
	ctx := context.Background()
	fv, c := newFakeVault(t)
	r := &secretBackendResource{client: c}
	sch, typ := schemaOf(t, r)

	plan := tfsdk.Plan{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}
	plan.Set(ctx, backendModel())
	createResp := resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &createResp)
	if createResp.Diagnostics.HasError() {
		t.Fatalf("create: %v", createResp.Diagnostics)
	}

	delete(fv.data, "pdbmux/config")
	readResp := resource.ReadResponse{State: createResp.State}
	r.Read(ctx, resource.ReadRequest{State: createResp.State}, &readResp)
	if readResp.Diagnostics.HasError() {
		t.Fatalf("read: %v", readResp.Diagnostics)
	}
	var got secretBackendModel
	readResp.State.Get(ctx, &got)
	if !got.BaseURL.IsNull() || !got.AdminToken.IsNull() || !got.MaxTokenTTL.IsNull() ||
		!got.RequestTimeoutSeconds.IsNull() || !got.AllowInsecureHTTP.IsNull() || !got.CACert.IsNull() {
		t.Errorf("config attrs should be null after config removal, got %+v", got)
	}
	if got.Path.ValueString() != "pdbmux" || got.DefaultLeaseTTL.ValueInt64() != 300 {
		t.Errorf("mount attrs = %+v", got)
	}

	updPlan := tfsdk.Plan{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}
	updPlan.Set(ctx, backendModel())
	updResp := resource.UpdateResponse{State: readResp.State}
	r.Update(ctx, resource.UpdateRequest{Plan: updPlan, State: readResp.State}, &updResp)
	if updResp.Diagnostics.HasError() {
		t.Fatalf("update: %v", updResp.Diagnostics)
	}
	if cfg := fv.data["pdbmux/config"]; cfg["base_url"] != "https://pdbmux.example.com" || cfg["admin_token"] != "s3cret" {
		t.Errorf("config not rewritten: %v", cfg)
	}
}

func TestSecretBackendResourceCreateRollsBackMount(t *testing.T) {
	ctx := context.Background()
	fv, c := newFakeVault(t)
	fv.failWrites["pdbmux/config"] = true
	r := &secretBackendResource{client: c}
	sch, typ := schemaOf(t, r)
	plan := tfsdk.Plan{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}
	plan.Set(ctx, backendModel())

	resp := resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &resp)
	if !resp.Diagnostics.HasError() || resp.Diagnostics.ErrorsCount() != 1 {
		t.Fatalf("diagnostics = %v, want only the config write error", resp.Diagnostics)
	}
	if _, ok := fv.mounts["pdbmux"]; ok {
		t.Errorf("mount should be rolled back after config write failure")
	}

	fv.failUnmounts["pdbmux"] = true
	resp = resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &resp)
	var rollback bool
	for _, d := range resp.Diagnostics {
		if d.Summary() == "failed to roll back pdbmux mount" && strings.Contains(d.Detail(), `"pdbmux"`) {
			rollback = true
		}
	}
	if !rollback {
		t.Errorf("diagnostics = %v, want a rollback error naming the mount", resp.Diagnostics)
	}
}

func TestSecretBackendImportStateTrimsSlashes(t *testing.T) {
	ctx := context.Background()
	r := &secretBackendResource{}
	sch, typ := schemaOf(t, r)
	resp := resource.ImportStateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}}
	r.ImportState(ctx, resource.ImportStateRequest{ID: "team/pdbmux/"}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("import: %v", resp.Diagnostics)
	}
	var got secretBackendModel
	resp.State.Get(ctx, &got)
	if got.Path.ValueString() != "team/pdbmux" {
		t.Errorf("imported path = %q, want team/pdbmux", got.Path.ValueString())
	}
}

func TestSecretBackendRoleCreateRefusesExisting(t *testing.T) {
	ctx := context.Background()
	fv, c := newFakeVault(t)
	fv.data["pdbmux/roles/janitor"] = map[string]interface{}{"ttl": 60}
	r := &secretBackendRoleResource{client: c}
	sch, typ := schemaOf(t, r)
	plan := tfsdk.Plan{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}
	if d := plan.Set(ctx, baseRole(t)); d.HasError() {
		t.Fatalf("plan.Set: %v", d)
	}
	resp := resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &resp)
	if !resp.Diagnostics.HasError() || resp.Diagnostics[0].Summary() != "pdbmux role already exists" {
		t.Errorf("diagnostics = %v, want pdbmux role already exists", resp.Diagnostics)
	}
	if fv.data["pdbmux/roles/janitor"]["ttl"] != 60 {
		t.Errorf("existing role was overwritten: %v", fv.data["pdbmux/roles/janitor"])
	}
}

func TestSecretBackendResourceCreateRollbackSurvivesCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fv, c := newFakeVault(t)
	fv.failWrites["pdbmux/config"] = true
	fv.onWrite = func(p string) {
		if p == "pdbmux/config" {
			cancel()
		}
	}
	r := &secretBackendResource{client: c}
	sch, typ := schemaOf(t, r)
	plan := tfsdk.Plan{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}
	plan.Set(ctx, backendModel())

	resp := resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &resp)
	if ctx.Err() == nil {
		t.Fatalf("request context should have been cancelled during the config write")
	}
	if !resp.Diagnostics.HasError() {
		t.Fatalf("create should fail when the config write fails")
	}
	for _, d := range resp.Diagnostics {
		if d.Summary() == "failed to roll back pdbmux mount" {
			t.Errorf("rollback should not inherit the cancelled context: %v", d.Detail())
		}
	}
	if _, ok := fv.mounts["pdbmux"]; ok {
		t.Errorf("mount should be rolled back after a cancelled config write")
	}
}

func TestSecretBackendRoleCreateKeepsStateOnReadBackFailure(t *testing.T) {
	ctx := context.Background()
	fv, c := newFakeVault(t)
	fv.onWrite = func(p string) { fv.failReads[p] = true }
	r := &secretBackendRoleResource{client: c}
	sch, typ := schemaOf(t, r)
	m := baseRole(t)
	plan := tfsdk.Plan{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}
	if d := plan.Set(ctx, m); d.HasError() {
		t.Fatalf("plan.Set: %v", d)
	}
	resp := resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(typ, nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &resp)
	if !resp.Diagnostics.HasError() || resp.Diagnostics[0].Summary() != "failed to read back pdbmux role" {
		t.Fatalf("diagnostics = %v, want failed to read back pdbmux role", resp.Diagnostics)
	}
	if _, ok := fv.data["pdbmux/roles/janitor"]; !ok {
		t.Fatalf("role should have been written")
	}
	if resp.State.Raw.IsNull() {
		t.Fatalf("state must be set so the written role stays tracked")
	}
	var got secretBackendRoleModel
	resp.State.Get(ctx, &got)
	if got.Backend.ValueString() != "pdbmux" || got.Name.ValueString() != "janitor" || got.TTL.ValueInt64() != m.TTL.ValueInt64() {
		t.Errorf("state = %+v, want the planned role", got)
	}
}

func TestImportStateRejectsInvalidMountPath(t *testing.T) {
	ctx := context.Background()
	br := &secretBackendResource{}
	bsch, btyp := schemaOf(t, br)
	for _, id := range []string{"", "/", "//"} {
		resp := resource.ImportStateResponse{State: tfsdk.State{Schema: bsch.Schema, Raw: tftypes.NewValue(btyp, nil)}}
		br.ImportState(ctx, resource.ImportStateRequest{ID: id}, &resp)
		if !resp.Diagnostics.HasError() || resp.Diagnostics[0].Summary() != "invalid import ID" {
			t.Errorf("backend import %q: diagnostics = %v, want invalid import ID", id, resp.Diagnostics)
		}
	}

	rr := &secretBackendRoleResource{}
	rsch, rtyp := schemaOf(t, rr)
	for _, id := range []string{"/pdbmux/roles/janitor", "pdbmux//roles/janitor"} {
		resp := resource.ImportStateResponse{State: tfsdk.State{Schema: rsch.Schema, Raw: tftypes.NewValue(rtyp, nil)}}
		rr.ImportState(ctx, resource.ImportStateRequest{ID: id}, &resp)
		if !resp.Diagnostics.HasError() {
			t.Errorf("role import %q should fail", id)
		}
	}
}
