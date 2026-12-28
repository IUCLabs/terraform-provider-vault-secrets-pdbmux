package provider

import (
	"context"
	"testing"
)

func TestClientMountLifecycle(t *testing.T) {
	ctx := context.Background()
	fv, c := newFakeVault(t)

	if err := c.enableMount(ctx, "pdbmux", defaultPluginType, "desc", mountConfig{DefaultLeaseTTL: "60s"}); err != nil {
		t.Fatalf("enableMount: %v", err)
	}
	err := c.enableMount(ctx, "pdbmux", defaultPluginType, "desc", mountConfig{})
	if !isMountAlreadyExists(err) {
		t.Errorf("second enableMount err = %v, want path-in-use", err)
	}

	m, err := c.mountInfo(ctx, "pdbmux/")
	if err != nil || m == nil {
		t.Fatalf("mountInfo = %v, %v", m, err)
	}
	if m.Type != defaultPluginType || m.Description != "desc" || m.Config.DefaultLeaseTTL != 60 {
		t.Errorf("mount = %+v", m)
	}

	if err := c.tuneMount(ctx, "pdbmux", "new", mountConfig{DefaultLeaseTTL: "system", MaxLeaseTTL: "120s"}); err != nil {
		t.Fatalf("tuneMount: %v", err)
	}
	if got := fv.mounts["pdbmux"]; got.Description != "new" || got.DefaultLeaseTTL != 0 || got.MaxLeaseTTL != 120 {
		t.Errorf("after tune = %+v", got)
	}

	if err := c.disableMount(ctx, "pdbmux"); err != nil {
		t.Fatalf("disableMount: %v", err)
	}
	if m, err := c.mountInfo(ctx, "pdbmux"); err != nil || m != nil {
		t.Errorf("mountInfo after disable = %v, %v", m, err)
	}
}

func TestClientLogicalRoundTrip(t *testing.T) {
	ctx := context.Background()
	_, c := newFakeVault(t)

	p := rolePath("pdbmux/", "janitor")
	if p != "pdbmux/roles/janitor" {
		t.Fatalf("rolePath = %q", p)
	}
	if got := configPath("pdbmux/"); got != "pdbmux/config" {
		t.Errorf("configPath = %q", got)
	}
	if d, err := c.read(ctx, p); err != nil || d != nil {
		t.Fatalf("read missing = %v, %v; want nil, nil", d, err)
	}
	if err := c.write(ctx, p, map[string]interface{}{"operations": []string{"clean"}}); err != nil {
		t.Fatalf("write: %v", err)
	}
	d, err := c.read(ctx, p)
	if err != nil || d == nil {
		t.Fatalf("read = %v, %v", d, err)
	}
	if ops := toStringSlice(d["operations"]); len(ops) != 1 || ops[0] != "clean" {
		t.Errorf("operations = %v", d["operations"])
	}
	if err := c.delete(ctx, p); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if d, _ := c.read(ctx, p); d != nil {
		t.Errorf("read after delete = %v", d)
	}
}
