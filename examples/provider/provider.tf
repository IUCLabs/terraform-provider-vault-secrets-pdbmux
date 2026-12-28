terraform {
  required_providers {
    pdbmux = {
      source = "artifactapi.k8s.syd1.au.unkin.net/terraform-unkin/vault-secrets-pdbmux"
    }
  }
}

# address and token fall back to VAULT_ADDR and VAULT_TOKEN.
provider "pdbmux" {
  address = "https://vault.example.com:8200"
}
