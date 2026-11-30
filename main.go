// Command terraform-provider-generator writes an OpenTofu/Terraform
// provider's resource and data source definitions from InfraPI contracts,
// OpenAPI 3.0 files as `infrapi-cli app` writes them: each resource's and
// data source's fields, one per property of its schema, typed as the
// contract types it.
//
//	terraform-provider-generator -package provider -o internal/provider/zz_generated.go api/system-v1.yaml api/catalog-v1.yaml
//
// What a contract's paths do not say comes from its x-infrapi-terraform
// extensions: see README.md.
package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	out := flag.String("o", "zz_generated.go", "the file to write")
	pkg := flag.String("package", "provider", "its Go package")
	flag.Usage = func() {
		_, _ = fmt.Fprintln(flag.CommandLine.Output(), "usage: terraform-provider-generator [-package provider] [-o zz_generated.go] contract.yaml...")
		flag.PrintDefaults()
	}
	flag.Parse()
	if err := run(*pkg, *out, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "terraform-provider-generator:", err)
		os.Exit(1)
	}
}

func run(pkg, out string, contracts []string) error {
	if len(contracts) == 0 {
		return fmt.Errorf("no contract given")
	}
	src, err := generate(pkg, contracts)
	if err != nil {
		return err
	}
	return os.WriteFile(out, src, 0o644) //#nosec G306 -- a source file
}
