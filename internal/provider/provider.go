package provider

import (
	"context"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ provider.Provider = &pdbmuxProvider{}

type pdbmuxProvider struct {
	version string
}

type pdbmuxProviderModel struct {
	Address types.String `tfsdk:"address"`
	Token   types.String `tfsdk:"token"`
}

func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &pdbmuxProvider{version: version}
	}
}

func (p *pdbmuxProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	// Registry type is vault-secrets-pdbmux; declare it under the local name "pdbmux".
	resp.TypeName = "pdbmux"
	resp.Version = p.version
}

func (p *pdbmuxProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description:         "Manages the pdbmux secrets engine (vault-plugin-secrets-pdbmux) on HashiCorp Vault or OpenBao: its mount, pdbmux connection config, and roles.",
		MarkdownDescription: "Manages the pdbmux secrets engine ([vault-plugin-secrets-pdbmux](https://github.com/IUCLabs/vault-plugin-secrets-pdbmux)) on HashiCorp Vault or OpenBao: its mount, pdbmux connection config, and roles. The engine mints short-lived pdbmux tokens scoped to node-management operations, backends, and certname patterns.",
		Attributes: map[string]schema.Attribute{
			"address": schema.StringAttribute{
				Description: "Address of the Vault/OpenBao server. Falls back to the VAULT_ADDR environment variable.",
				Optional:    true,
			},
			"token": schema.StringAttribute{
				Description: "Token used to authenticate to Vault/OpenBao. Falls back to the VAULT_TOKEN environment variable.",
				Optional:    true,
				Sensitive:   true,
			},
		},
	}
}

func (p *pdbmuxProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config pdbmuxProviderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if config.Address.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("address"), "unknown Vault address",
			"The provider \"address\" is not known until apply. Set it to a value known at plan time, or leave it unset to use VAULT_ADDR.")
	}
	if config.Token.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("token"), "unknown Vault token",
			"The provider \"token\" is not known until apply. Set it to a value known at plan time, or leave it unset to use VAULT_TOKEN.")
	}
	if resp.Diagnostics.HasError() {
		return
	}

	address := os.Getenv("VAULT_ADDR")
	if !config.Address.IsNull() && config.Address.ValueString() != "" {
		address = config.Address.ValueString()
	}

	token := os.Getenv("VAULT_TOKEN")
	if !config.Token.IsNull() && config.Token.ValueString() != "" {
		token = config.Token.ValueString()
	}

	if address == "" {
		resp.Diagnostics.AddError(
			"missing Vault address",
			"Set the provider \"address\" attribute or the VAULT_ADDR environment variable.",
		)
		return
	}

	client, err := newVaultClient(address, token)
	if err != nil {
		resp.Diagnostics.AddError("failed to create Vault client", err.Error())
		return
	}

	resp.DataSourceData = client
	resp.ResourceData = client
}

func (p *pdbmuxProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewSecretBackendResource,
		NewSecretBackendRoleResource,
	}
}

func (p *pdbmuxProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return nil
}
