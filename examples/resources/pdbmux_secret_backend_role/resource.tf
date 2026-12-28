# Tokens minted from pdbmux/creds/decomm may fully decommission nodes under
# ci.example.com on two backends. ca-clean and clean need patterns that end in
# a literal domain of at least two labels.
resource "pdbmux_secret_backend_role" "decomm" {
  backend           = pdbmux_secret_backend.pdbmux.path
  name              = "decomm"
  operations        = ["deactivate", "delete", "ca-clean", "clean"]
  backends          = ["pdb-a", "pdb-b"]
  certname_patterns = ["*.ci.example.com"]
  label             = "terraform-decomm"
  ttl               = 900
  max_ttl           = 3600
}

# Deactivate any node, on a single backend. ttl is required and must stay
# within pdbmux's max_token_ttl (24h by default).
resource "pdbmux_secret_backend_role" "staging_deactivate" {
  backend           = pdbmux_secret_backend.pdbmux.path
  name              = "staging-deactivate"
  operations        = ["deactivate"]
  backends          = ["staging"]
  certname_patterns = ["*"]
  ttl               = 600
}
