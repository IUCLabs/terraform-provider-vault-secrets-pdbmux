package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                   = &secretBackendRoleResource{}
	_ resource.ResourceWithImportState    = &secretBackendRoleResource{}
	_ resource.ResourceWithValidateConfig = &secretBackendRoleResource{}
)

type secretBackendRoleResource struct {
	client *vaultClient
}

type secretBackendRoleModel struct {
	Backend          types.String `tfsdk:"backend"`
	Name             types.String `tfsdk:"name"`
	Operations       types.Set    `tfsdk:"operations"`
	Backends         types.Set    `tfsdk:"backends"`
	CertnamePatterns types.Set    `tfsdk:"certname_patterns"`
	Label            types.String `tfsdk:"label"`
	TTL              types.Int64  `tfsdk:"ttl"`
	MaxTTL           types.Int64  `tfsdk:"max_ttl"`
}

func NewSecretBackendRoleResource() resource.Resource {
	return &secretBackendRoleResource{}
}

func (r *secretBackendRoleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_secret_backend_role"
}

func (r *secretBackendRoleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a role on the pdbmux secrets engine that mints short-lived pdbmux tokens scoped to node-management operations, backends, and certname patterns.",
		Attributes: map[string]schema.Attribute{
			"backend": schema.StringAttribute{
				Description: "Mount path of the pdbmux secrets engine.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringCheck{description: "must be a mount path without leading or trailing '/'", check: checkMountPath},
				},
			},
			"name": schema.StringAttribute{
				Description: "Name of the role. Lower case word characters, '.', '@' or '-'.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringCheck{description: "must be a lower-case Vault role name", check: checkRoleName},
				},
			},
			"operations": schema.SetAttribute{
				Description: "Operations a minted token may perform: a non-empty subset of ca-clean, clean, deactivate, delete. With ca-clean or clean, every certname pattern must be a literal certname or end in a literal domain of at least two labels (e.g. *.example.com).",
				ElementType: types.StringType,
				Required:    true,
				Validators: []validator.Set{
					setvalidator.SizeAtLeast(1),
					setvalidator.ValueStringsAre(stringvalidator.OneOf(validOperations...)),
				},
			},
			"backends": schema.SetAttribute{
				Description: "pdbmux backend names a minted token may act on (non-empty). pdbmux refuses names it does not have configured when a token is minted.",
				ElementType: types.StringType,
				Required:    true,
				Validators: []validator.Set{
					setvalidator.SizeAtLeast(1),
					setvalidator.ValueStringsAre(stringCheck{description: "must be a non-empty name without surrounding whitespace", check: checkTrimmed}),
				},
			},
			"certname_patterns": schema.SetAttribute{
				Description: "Certname globs (Go path.Match syntax) a minted token may act on (non-empty). Lower case, using only a-z, 0-9, '.', '_', '-' and the glob characters *?[]\\!^.",
				ElementType: types.StringType,
				Required:    true,
				Validators: []validator.Set{
					setvalidator.SizeAtLeast(1),
					setvalidator.ValueStringsAre(stringCheck{description: "must be a lower-case certname glob of a-z, 0-9, '.', '_', '-' and *?[]\\!^", check: checkCertnamePattern}),
				},
			},
			"label": schema.StringAttribute{
				Description: "Default label recorded on minted tokens (at most 256 bytes, no control characters). Omit to have the engine generate vault-<role>-<random>.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
					stringCheck{description: "must be at most 256 bytes with no control characters", check: checkLabel},
				},
			},
			"ttl": schema.Int64Attribute{
				Description: "Lease TTL in seconds for tokens minted from this role. Required by the engine; must not exceed the backend's max_token_ttl (24h by default), which the engine enforces on write. Leases are not renewable.",
				Required:    true,
				Validators: []validator.Int64{
					int64validator.AtLeast(1),
				},
			},
			"max_ttl": schema.Int64Attribute{
				Description: "Maximum lease TTL in seconds for tokens minted from this role. Omit to use the mount's max lease TTL. Must not be lower than ttl, nor exceed the backend's max_token_ttl (enforced by the engine on write).",
				Optional:    true,
				Validators: []validator.Int64{
					int64validator.AtLeast(1),
				},
			},
		},
	}
}

func (r *secretBackendRoleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m secretBackendRoleModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !m.TTL.IsNull() && !m.TTL.IsUnknown() && !m.MaxTTL.IsNull() && !m.MaxTTL.IsUnknown() &&
		m.TTL.ValueInt64() > m.MaxTTL.ValueInt64() {
		resp.Diagnostics.AddAttributeError(path.Root("ttl"), "Invalid ttl", "ttl must not be greater than max_ttl")
	}

	if m.Operations.IsUnknown() || m.Operations.IsNull() || m.CertnamePatterns.IsUnknown() || m.CertnamePatterns.IsNull() {
		return
	}
	var ops []string
	resp.Diagnostics.Append(m.Operations.ElementsAs(ctx, &ops, true)...)
	if resp.Diagnostics.HasError() || !hasCleanOperation(ops) {
		return
	}
	for _, e := range m.CertnamePatterns.Elements() {
		s, ok := e.(types.String)
		if !ok || s.IsUnknown() || s.IsNull() {
			continue
		}
		if p := s.ValueString(); !cleanSafePattern(p) {
			resp.Diagnostics.AddAttributeError(
				path.Root("certname_patterns"),
				"Certname pattern too broad for ca-clean/clean",
				fmt.Sprintf("certname pattern %q is too broad for ca-clean/clean: each pattern must be a literal certname or end in a literal domain of at least two labels (e.g. *.example.com)", p),
			)
		}
	}
}

func (r *secretBackendRoleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *secretBackendRoleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan secretBackendRoleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	data, diags := roleData(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	p := rolePath(plan.Backend.ValueString(), plan.Name.ValueString())
	existing, err := r.client.read(ctx, p)
	if err != nil {
		resp.Diagnostics.AddError("failed to check for existing pdbmux role", err.Error())
		return
	}
	if existing != nil {
		resp.Diagnostics.AddError(
			"pdbmux role already exists",
			fmt.Sprintf("A role already exists at %q. Import it instead of creating it.", p),
		)
		return
	}
	if err := r.client.write(ctx, p, data); err != nil {
		resp.Diagnostics.AddError("failed to create pdbmux role", err.Error())
		return
	}
	written := plan
	if d := r.readInto(ctx, &plan); d.HasError() {
		resp.Diagnostics.Append(d...)
		resp.Diagnostics.Append(resp.State.Set(ctx, written)...)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *secretBackendRoleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state secretBackendRoleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	role, err := r.client.read(ctx, rolePath(state.Backend.ValueString(), state.Name.ValueString()))
	if err != nil {
		resp.Diagnostics.AddError("failed to read pdbmux role", err.Error())
		return
	}
	if role == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(applyRoleData(&state, role)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *secretBackendRoleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan secretBackendRoleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	data, diags := roleData(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.write(ctx, rolePath(plan.Backend.ValueString(), plan.Name.ValueString()), data); err != nil {
		resp.Diagnostics.AddError("failed to update pdbmux role", err.Error())
		return
	}
	resp.Diagnostics.Append(r.readInto(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *secretBackendRoleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state secretBackendRoleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.delete(ctx, rolePath(state.Backend.ValueString(), state.Name.ValueString())); err != nil {
		resp.Diagnostics.AddError("failed to delete pdbmux role", err.Error())
		return
	}
}

func (r *secretBackendRoleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	backend, name, ok := splitBackendName(req.ID, "roles")
	if !ok || checkMountPath(backend) != nil {
		resp.Diagnostics.AddError(
			"invalid import ID",
			fmt.Sprintf("expected \"<backend>/roles/<name>\", got %q", req.ID),
		)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("backend"), backend)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
}

func (r *secretBackendRoleResource) readInto(ctx context.Context, m *secretBackendRoleModel) diag.Diagnostics {
	var diags diag.Diagnostics
	role, err := r.client.read(ctx, rolePath(m.Backend.ValueString(), m.Name.ValueString()))
	if err != nil {
		diags.AddError("failed to read back pdbmux role", err.Error())
		return diags
	}
	if role == nil {
		diags.AddError("role missing after write", "the role was not found immediately after being written")
		return diags
	}
	return applyRoleData(m, role)
}

// roleData sends every field: the engine keeps omitted fields on update, so a
// removed label or max_ttl would otherwise stay in place.
func roleData(ctx context.Context, m secretBackendRoleModel) (map[string]interface{}, diag.Diagnostics) {
	var diags diag.Diagnostics
	data := map[string]interface{}{
		"label":   m.Label.ValueString(),
		"ttl":     m.TTL.ValueInt64(),
		"max_ttl": m.MaxTTL.ValueInt64(),
	}
	for key, set := range map[string]types.Set{
		"operations":        m.Operations,
		"backends":          m.Backends,
		"certname_patterns": m.CertnamePatterns,
	} {
		vals := []string{}
		if !set.IsNull() && !set.IsUnknown() {
			diags.Append(set.ElementsAs(ctx, &vals, false)...)
		}
		data[key] = vals
	}
	return data, diags
}

func applyRoleData(m *secretBackendRoleModel, role map[string]interface{}) diag.Diagnostics {
	var diags diag.Diagnostics
	ctx := context.Background()

	for _, f := range []struct {
		key string
		dst *types.Set
	}{
		{"operations", &m.Operations},
		{"backends", &m.Backends},
		{"certname_patterns", &m.CertnamePatterns},
	} {
		s, d := types.SetValueFrom(ctx, types.StringType, toStringSlice(role[f.key]))
		diags.Append(d...)
		*f.dst = s
	}

	label, _ := role["label"].(string)
	if label == "" && (m.Label.IsNull() || m.Label.IsUnknown()) {
		m.Label = types.StringNull()
	} else {
		m.Label = types.StringValue(label)
	}

	ttl, _ := toInt64(role["ttl"])
	m.TTL = types.Int64Value(ttl)
	if n, ok := toInt64(role["max_ttl"]); ok && n != 0 {
		m.MaxTTL = types.Int64Value(n)
	} else {
		m.MaxTTL = types.Int64Null()
	}
	return diags
}
