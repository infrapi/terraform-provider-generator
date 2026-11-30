# AGENT.md

Working notes for coding agents on this repository. The workspace's
`../AGENT.md` applies too; this file wins here.

## Project

`github.com/infrapi/terraform-provider-generator`: a command, run with
`go tool` from a provider's `go:generate`, that writes the provider's
`zz_generated.go` (`resourceDefs`, `dataSourceDefs`, `apiRoots`) from
InfraPI contracts, and `runtime`, the package those definitions run on
(the provider, its resources and data sources, the client). README.md
says what it reads from a contract, the `x-infrapi-terraform` extension
and the runtime's Provider.

```text
main.go        flags, run
contract.go    the contract read: ordered paths, parameters, schemas, extensions
generate.go    derive (resources and data sources from the paths), generate (the Go file)
fields.go      a schema's properties as fields
runtime/       Provider, Resource/DataSource/Field, Client (Kut's pkg/client), schemas, conversions
runtime/internal/computetest/  the generator's output for testdata/compute: the runtime's tests run it
testdata/      kayra/ (Kayra's contracts, a copy, and their golden output), compute/ (an app init project's)
```

## Commands

```bash
make fmt lint security test   # the gate
make golden                   # the golden files again: read their diff
```

## Conventions

- The output is typed by `runtime` (`runtime.Resource`, `runtime.Field`,
  `runtime.String`...): a change of the definitions changes both, and
  `make golden` shows it compiling (`runtime/internal/computetest`).
- The runtime is generic: nothing of Kayra's in it. What a provider adds
  (Kayra's discovery, its `kayra_api_spec`) goes through `Provider.Discover`
  and `Provider.Extra`.
- Derive from the contract's conventions first. Add a key to
  `x-infrapi-terraform` only for what the paths cannot say, and document it
  in README.md.
- `testdata/kayra` is a copy of `kayra/api`: copy it again after a
  change of Kayra's contracts, then `make golden`.
- Examples use `compute.infrapi.io`, never puppet or giservices.io.
