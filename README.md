# Terraform Provider for the pdbmux Vault secrets engine

This provider manages the pdbmux secrets engine
([vault-plugin-secrets-pdbmux](https://github.com/IUCLabs/vault-plugin-secrets-pdbmux))
on HashiCorp Vault or OpenBao: the engine's mount, its
[pdbmux](https://github.com/IUCLabs/pdbmux) connection config, and its roles.
The engine mints short-lived pdbmux tokens scoped to node-management
operations (`deactivate`, `delete`, `ca-clean`, `clean`), backends, and
certname patterns.

Works with Terraform and OpenTofu.

- [Provider documentation](docs/index.md)
- [`pdbmux_secret_backend`](docs/resources/secret_backend.md)
- [`pdbmux_secret_backend_role`](docs/resources/secret_backend_role.md)

## Requirements

- Terraform 1.0+ or OpenTofu 1.6+
- Vault 1.12+ or OpenBao 2.x with
  [vault-plugin-secrets-pdbmux](https://github.com/IUCLabs/vault-plugin-secrets-pdbmux)
  registered in the plugin catalog
- Go 1.25+ to build from source

## Usage

Prebuilt provider archives are on the [releases page](https://github.com/IUCLabs/terraform-provider-vault-secrets-pdbmux/releases).

The provider type is `vault-secrets-pdbmux`; declare it under the local name
`pdbmux` so its resources are `pdbmux_*`.

```hcl
terraform {
  required_providers {
    pdbmux = {
      source = "artifactapi.k8s.syd1.au.unkin.net/terraform-unkin/vault-secrets-pdbmux"
    }
  }
}

# address and token fall back to VAULT_ADDR and VAULT_TOKEN.
provider "pdbmux" {}

resource "pdbmux_secret_backend" "pdbmux" {
  path        = "pdbmux"
  base_url    = "https://pdbmux.example.com"
  admin_token = var.pdbmux_admin_token
}

resource "pdbmux_secret_backend_role" "decomm" {
  backend           = pdbmux_secret_backend.pdbmux.path
  name              = "decomm"
  operations        = ["deactivate", "ca-clean", "clean"]
  backends          = ["pdb-a"]
  certname_patterns = ["*.example.com"]
  ttl               = 600
  max_ttl           = 3600
}
```

Tokens are then minted with `vault read pdbmux/creds/decomm`.

`base_url` must use `https`; set `allow_insecure_http = true` on the backend
to permit `http` (the admin token and minted tokens then cross the network in
clear text). This and `ca_cert` (a PEM bundle) are checked at plan time.

`max_token_ttl` on the backend (seconds, default 86400) should match pdbmux's
own `max_token_ttl`. Every role needs a `ttl`, and `ttl` and `max_ttl` must not
exceed the backend's `max_token_ttl`. The provider cannot compare values across
resources, so the engine enforces this when the role is written: keep roles
within the backend's limit. Leases are not renewable; mint a new token instead.

The provider checks roles at plan time the way the engine does on write:
`operations` must be a subset of `ca-clean`, `clean`, `deactivate`, `delete`;
`backends` and `certname_patterns` must be non-empty; patterns must be lower
case Go `path.Match` globs using only `a-z`, `0-9`, `.`, `_`, `-` and the glob
characters `*?[]\!^`; and with `ca-clean` or `clean` every pattern must be a
literal certname or end in a literal domain of at least two labels
(`*.example.com`, not `*` or `*.com`).

## Development

```sh
make build   # build the provider binary
make test    # unit tests
make lint    # go vet
make docs    # regenerate docs/ with tfplugindocs
```

`make install` copies the binary into `~/.terraform.d/plugins` for local
testing.

## License

[MIT](LICENSE)
