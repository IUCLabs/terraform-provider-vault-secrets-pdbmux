// Command terraform-provider-vault-secrets-pdbmux is the Terraform/OpenTofu
// provider for the vault-plugin-secrets-pdbmux secrets engine: it manages the
// engine's mount + connection config and its roles on
// HashiCorp Vault or OpenBao.
package main

//go:generate go tool tfplugindocs generate --provider-name pdbmux

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/IUCLabs/terraform-provider-vault-secrets-pdbmux/internal/provider"
)

var version = "0.0.1"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "enable debug mode")
	flag.Parse()

	opts := providerserver.ServeOpts{
		Address: "artifactapi.k8s.syd1.au.unkin.net/terraform-unkin/vault-secrets-pdbmux",
		Debug:   debug,
	}

	if err := providerserver.Serve(context.Background(), provider.New(version), opts); err != nil {
		log.Fatal(err)
	}
}
