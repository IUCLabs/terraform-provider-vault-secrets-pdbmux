package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                   = &secretBackendResource{}
	_ resource.ResourceWithImportState    = &secretBackendResource{}
	_ resource.ResourceWithValidateConfig = &secretBackendResource{}
)

const (
	defaultPluginType  = "vault-plugin-secrets-pdbmux"
	defaultMaxTokenTTL = 86400
)

type secretBackendResource struct {
	client *vaultClient
}

type secretBackendModel struct {
	Path                  types.String `tfsdk:"path"`
	Plugin                types.String `tfsdk:"plugin"`
	Description           types.String `tfsdk:"description"`
	DefaultLeaseTTL       types.Int64  `tfsdk:"default_lease_ttl_seconds"`
	MaxLeaseTTL           types.Int64  `tfsdk:"max_lease_ttl_seconds"`
	BaseURL               types.String `tfsdk:"base_url"`
	AdminToken            types.String `tfsdk:"admin_token"`
	CACert                types.String `tfsdk:"ca_cert"`
	RequestTimeoutSeconds types.Int64  `tfsdk:"request_timeout_seconds"`
	AllowInsecureHTTP     types.Bool   `tfsdk:"allow_insecure_http"`
	MaxTokenTTL           types.Int64  `tfsdk:"max_token_ttl"`
}

func NewSecretBackendResource() resource.Resource {
	return &secretBackendResource{}
}

func (r *secretBackendResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_secret_backend"
}

func (r *secretBackendResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Mounts the pdbmux secrets engine and writes its config: the pdbmux base URL, admin token, optional CA certificate, request timeout and pdbmux's max_token_ttl. Leases on minted tokens are not renewable.",
		Attributes: map[string]schema.Attribute{
			"path": schema.StringAttribute{
				Description: "Mount path for the pdbmux secrets engine (e.g. \"pdbmux\"), without leading or trailing '/'.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringCheck{description: "must be a mount path without leading or trailing '/'", check: checkMountPath},
				},
			},
			"plugin": schema.StringAttribute{
				Description: "Name of the plugin in the catalog to mount. Defaults to vault-plugin-secrets-pdbmux.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(defaultPluginType),
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"description": schema.StringAttribute{
				Description: "Human-readable description of the mount.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"default_lease_ttl_seconds": schema.Int64Attribute{
				Description: "Default lease TTL in seconds for the mount. 0 uses the system default.",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(0),
				Validators: []validator.Int64{
					int64validator.AtLeast(0),
				},
			},
			"max_lease_ttl_seconds": schema.Int64Attribute{
				Description: "Maximum lease TTL in seconds for the mount. 0 uses the system default.",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(0),
				Validators: []validator.Int64{
					int64validator.AtLeast(0),
				},
			},
			"base_url": schema.StringAttribute{
				Description: "Base URL of the pdbmux deployment (e.g. https://pdbmux.example.com). Must use https unless allow_insecure_http is true.",
				Required:    true,
			},
			"allow_insecure_http": schema.BoolAttribute{
				Description: "Permit an http:// base_url. The admin token and minted tokens then cross the network in clear text. Defaults to false.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"max_token_ttl": schema.Int64Attribute{
				Description: "pdbmux's max_token_ttl in seconds. The engine refuses role ttl/max_ttl above it and clamps minted TTLs to it. Set it to match the pdbmux deployment. Defaults to 86400 (24h).",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(defaultMaxTokenTTL),
				Validators: []validator.Int64{
					int64validator.AtLeast(1),
				},
			},
			"admin_token": schema.StringAttribute{
				Description: "pdbmux admin token the engine authenticates with. Sensitive; stored in state, never read back from the engine.",
				Required:    true,
				Sensitive:   true,
			},
			"ca_cert": schema.StringAttribute{
				Description: "PEM CA certificate used to verify pdbmux's TLS certificate. Omit to use the system trust store.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
					stringCheck{description: "must be a PEM certificate bundle", check: checkCACert},
				},
			},
			"request_timeout_seconds": schema.Int64Attribute{
				Description: "HTTP timeout in seconds for calls from the engine to the pdbmux admin API. Defaults to 30.",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(30),
				Validators: []validator.Int64{
					int64validator.AtLeast(1),
				},
			},
		},
	}
}

func (r *secretBackendResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m secretBackendModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.BaseURL.IsNull() || m.BaseURL.IsUnknown() || m.AllowInsecureHTTP.IsUnknown() {
		return
	}
	if err := checkBaseURL(m.BaseURL.ValueString(), m.AllowInsecureHTTP.ValueBool()); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("base_url"), "Invalid base_url", err.Error())
	}
}

func (r *secretBackendResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*vaultClient)
	if !ok {
		resp.Diagnostics.AddError("unexpected provider data type", fmt.Sprintf("got %T", req.ProviderData))
		return
	}
	r.client = client
}

func (r *secretBackendResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan secretBackendModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	mountPath := plan.Path.ValueString()

	err := r.client.enableMount(ctx, mountPath, plan.Plugin.ValueString(), plan.Description.ValueString(), leaseConfig(plan, false))
	if err != nil {
		if isMountAlreadyExists(err) {
			resp.Diagnostics.AddError(
				"mount path already in use",
				fmt.Sprintf("A secrets engine is already mounted at %q. Import it or choose another path.", mountPath),
			)
			return
		}
		resp.Diagnostics.AddError("failed to enable pdbmux secrets engine", err.Error())
		return
	}

	if err := r.client.write(ctx, configPath(mountPath), r.configData(plan)); err != nil {
		resp.Diagnostics.AddError("failed to write pdbmux config", err.Error())
		if rbErr := r.client.disableMount(context.WithoutCancel(ctx), mountPath); rbErr != nil {
			resp.Diagnostics.AddError(
				"failed to roll back pdbmux mount",
				fmt.Sprintf("The mount at %q was enabled but its config could not be written, and disabling it again failed: %s. Disable it manually or import it.", mountPath, rbErr),
			)
		}
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *secretBackendResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state secretBackendModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	mountPath := state.Path.ValueString()

	mount, err := r.client.mountInfo(ctx, mountPath)
	if err != nil {
		resp.Diagnostics.AddError("failed to read mount", err.Error())
		return
	}
	if mount == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.Description = types.StringValue(mount.Description)
	if mount.Type != "" {
		state.Plugin = types.StringValue(mount.Type)
	}
	state.DefaultLeaseTTL = types.Int64Value(int64(mount.Config.DefaultLeaseTTL))
	state.MaxLeaseTTL = types.Int64Value(int64(mount.Config.MaxLeaseTTL))

	cfg, err := r.client.read(ctx, configPath(mountPath))
	if err != nil {
		resp.Diagnostics.AddError("failed to read pdbmux config", err.Error())
		return
	}
	if cfg == nil {
		// Config was removed out of band: null what it held so the next plan
		// rewrites it.
		state.BaseURL = types.StringNull()
		state.AdminToken = types.StringNull()
		state.CACert = types.StringNull()
		state.RequestTimeoutSeconds = types.Int64Null()
		state.AllowInsecureHTTP = types.BoolNull()
		state.MaxTokenTTL = types.Int64Null()
	} else {
		if v, ok := cfg["base_url"].(string); ok {
			state.BaseURL = types.StringValue(v)
		}
		if n, ok := toInt64(cfg["request_timeout_seconds"]); ok {
			state.RequestTimeoutSeconds = types.Int64Value(n)
		}
		if v, ok := cfg["allow_insecure_http"].(bool); ok {
			state.AllowInsecureHTTP = types.BoolValue(v)
		}
		if n, ok := toInt64(cfg["max_token_ttl"]); ok {
			state.MaxTokenTTL = types.Int64Value(n)
		}
		if v, _ := cfg["ca_cert"].(string); v != "" || !state.CACert.IsNull() {
			state.CACert = types.StringValue(v)
		}
		// admin_token is never returned by the engine; keep the state value.
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *secretBackendResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state secretBackendModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	mountPath := state.Path.ValueString()

	if !plan.Description.Equal(state.Description) ||
		!plan.DefaultLeaseTTL.Equal(state.DefaultLeaseTTL) ||
		!plan.MaxLeaseTTL.Equal(state.MaxLeaseTTL) {
		if err := r.client.tuneMount(ctx, mountPath, plan.Description.ValueString(), leaseConfig(plan, true)); err != nil {
			resp.Diagnostics.AddError("failed to tune mount", err.Error())
			return
		}
	}

	if err := r.client.write(ctx, configPath(mountPath), r.configData(plan)); err != nil {
		resp.Diagnostics.AddError("failed to update pdbmux config", err.Error())
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *secretBackendResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state secretBackendModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.disableMount(ctx, state.Path.ValueString()); err != nil {
		resp.Diagnostics.AddError("failed to disable pdbmux secrets engine", err.Error())
		return
	}
}

func (r *secretBackendResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := strings.Trim(req.ID, "/")
	if err := checkMountPath(id); err != nil {
		resp.Diagnostics.AddError("invalid import ID", fmt.Sprintf("expected a mount path, got %q: %s", req.ID, err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("path"), id)...)
}

// configData always sends ca_cert: the engine keeps omitted fields on update,
// so removing it from config must write "" to fall back to the system store.
func (r *secretBackendResource) configData(m secretBackendModel) map[string]interface{} {
	return map[string]interface{}{
		"base_url":                m.BaseURL.ValueString(),
		"admin_token":             m.AdminToken.ValueString(),
		"ca_cert":                 m.CACert.ValueString(),
		"request_timeout_seconds": m.RequestTimeoutSeconds.ValueInt64(),
		"allow_insecure_http":     m.AllowInsecureHTTP.ValueBool(),
		"max_token_ttl":           m.MaxTokenTTL.ValueInt64(),
	}
}

// leaseConfig renders the mount TTLs as Vault duration strings. 0 means the
// system default: omitted on mount, and "system" on tune so a TTL that was
// previously set is reset rather than left in place.
func leaseConfig(m secretBackendModel, tune bool) mountConfig {
	return mountConfig{
		DefaultLeaseTTL: ttlString(m.DefaultLeaseTTL, tune),
		MaxLeaseTTL:     ttlString(m.MaxLeaseTTL, tune),
	}
}

func ttlString(v types.Int64, tune bool) string {
	if v.IsNull() || v.IsUnknown() || v.ValueInt64() == 0 {
		if tune {
			return "system"
		}
		return ""
	}
	return fmt.Sprintf("%ds", v.ValueInt64())
}
