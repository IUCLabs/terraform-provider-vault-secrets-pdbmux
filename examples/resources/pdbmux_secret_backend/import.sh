# Import by mount path. admin_token is sensitive; it is stored in state but never
# read back from the engine, so set it in configuration after importing.
terraform import pdbmux_secret_backend.pdbmux pdbmux
