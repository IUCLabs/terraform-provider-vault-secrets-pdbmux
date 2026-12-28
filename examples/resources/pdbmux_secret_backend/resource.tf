variable "pdbmux_admin_token" {
  type      = string
  sensitive = true
}

resource "pdbmux_secret_backend" "pdbmux" {
  path        = "pdbmux"
  base_url    = "https://pdbmux.example.com"
  admin_token = var.pdbmux_admin_token

  default_lease_ttl_seconds = 900
  max_lease_ttl_seconds     = 3600
  request_timeout_seconds   = 30

  # Match pdbmux's own max_token_ttl; role ttl/max_ttl must stay within it.
  max_token_ttl = 86400
}
