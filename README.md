# terraform-provider-generator

Writes an OpenTofu/Terraform provider's resources and data sources from
InfraPI contracts: the OpenAPI 3.0 files `infrapi-cli app` writes, one per
API group. It reads the conventions those contracts follow, so a contract
needs few annotations, often none. Its `runtime` package is what the
generated definitions run on.

terraform-provider-kayra is generated with it, from Kayra's contracts.

## Usage

In a project from `infrapi-cli app init`, `infrapi-cli app provider`
writes the provider as a repository of its own, `terraform-provider-<name>`,
which is what the public registries need. Otherwise run `infrapi-cli app
generate --terraform`. It writes the provider's command and package once, pins the
generator in `go.mod`, and runs it at every `app generate`. See the CLI's
[Develop an API](https://infrapi.github.io/cli/develop/develop-an-api/#12-manage-it-with-opentofu).

Elsewhere, by hand:

The provider declares the generator as a tool in its `go.mod`:

```bash
go get -tool github.com/infrapi/terraform-provider-generator@latest
```

Then it runs the generator from a `go:generate` line:

```go
//go:generate go tool terraform-provider-generator -package provider -o internal/provider/zz_generated.go api/compute-v1.yaml
```

The flags:

- `-package`: the Go package of the file written, `provider` by default.
- `-o`: the file to write, `zz_generated.go` by default.

The arguments are the contracts. Their resources come out in the order of
the files given, then in the order of their paths.

The file declares three variables, all typed by the `runtime` package:

- `resourceDefs`;
- `dataSourceDefs`;
- `apiRoots`, the root of each group, `compute: /apis/compute.infrapi.io/v1`.

Each definition lists the object's paths, its keys and its fields. The
fields are typed as the contract types them.

## The runtime

`github.com/infrapi/terraform-provider-generator/runtime` turns the
definitions into a provider. It builds their schemas, requests and states
from the fields only. A whole provider is a few lines:

```go
func New(version string) func() provider.Provider {
	return runtime.New(runtime.Provider{
		Name: "compute", Product: "Compute", Env: "COMPUTE", Version: version,
		Description: "Manage compute: vms and flavors.",
		URLExample:  "https://compute.example.com",
		Roots:       apiRoots,
		Resources:   resourceDefs,
		DataSources: dataSourceDefs,
	})
}
```

Every provider gets the same configuration. Each attribute falls back to
`<Env>_<ATTRIBUTE>` when unset:

- `url`;
- `token` and `token_file`: a Kayra token, a personal access token or a
  service account's;
- `ca_cert` and `ca_cert_file`.

The client calls through lib's `pkg/client`. Reads and deletes are retried
on a 429 or a 5xx; a create is not. Every request carries the User-Agent
`terraform-provider-<name>/<version> Terraform/<version>`. An API's problem
(RFC 9457) becomes the diagnostic, with its solution.

A provider can also set:

- `Discover`: finds the roots at run time. Kayra's reads
  `/.well-known/kayra.json`.
- `Extra`: data sources written by hand, calling the `*runtime.Client`.

`runtime/docs` writes the registries' documentation from a provider's
schemas, read in process with no `terraform` binary. It uses
tfplugindocs' layout (`docs/index.md`, `docs/resources/`,
`docs/data-sources/`) and takes the examples from `examples/`:

```go
docs.Write(provider.New("docs"), docs.Options{Out: "docs", Examples: "examples", Product: "Compute"})
```

## What it reads from a contract

Paths are read relative to the group's root, `/apis/<group>/<version>`
(`info.x-infrapi-group`).

- **A resource.** A collection with a `POST` whose item, `<collection>/{x}`,
  has a `GET` and a `DELETE`. Its name comes from the `POST`'s
  `operationId`: `createVM` gives `vm`, `createApiRegistration` gives
  `api_registration`. Its schema is the `POST`'s `application/json` request
  body. A `PUT` on the item makes it updatable in place. Without one, every
  change replaces it.
- **Its keys.** The item's path parameters, in their order. The last one is
  the schema's property of the same name when there is one, and `name`
  otherwise. A parameter the schema doesn't have becomes an attribute of
  the path only, described as its parameter is (`namespace`).
- **Its data sources.** The item's `GET` gives the data source `<name>`. A
  subresource's `GET` that answers a `$ref` to an object gives
  `<name>_<sub>`: `/apiregistrations/{name}/status` gives
  `api_registration_status`.
- **Its attributes.** One per property:
  - `required` makes it required, `readOnly` computed, `writeOnly` kept
    out of the reads;
  - an `enum` is listed in its description;
  - Terraform's meta-arguments are renamed (`depends_on` becomes
    `dependencies`).
- **Left out.** A collection without an item `DELETE` (events), an action
  (`POST .../{name}/reboot`, `PUT .../sync`) and a `POST` without an item
  (`/check`).

The property types it knows:

| Contract | Attribute |
|----------|-----------|
| `string` | `kString` |
| `boolean` | `kBool` |
| `integer` | `kInt` |
| `array` of `string` | `kStrings` |
| `array` of objects | `kObjects` |
| `object` with properties | `kObject` |
| `object` with `additionalProperties: {type: string}` | `kStringMap` |

It refuses the others: `number`, an object without properties, a map of
anything but strings.

## `x-infrapi-terraform`

The extension covers what the paths don't say.

On a `POST`, the resource:

```yaml
post:
  operationId: createApiRegistration
  x-infrapi-terraform: {defaults: [version, sync_id]}
```

- `defaults` lists the properties the API sets when the request leaves them
  out. They become optional and computed. A nested one is written
  `parent.child`, for example `metadata.namespace`.
- `false` leaves the resource out.

On a `GET`, the data source:

- `false` leaves the data source out.

On a property:

```yaml
created_at: {type: string, readOnly: true, x-infrapi-terraform: {stable: true}}
token: {type: string, readOnly: true, x-infrapi-terraform: {stable: true, sensitive: true}}
```

- `stable` marks a `readOnly` property that never changes once set. The plan
  keeps its value instead of "known after apply".
- `sensitive` marks a property that a plan or a state must not show.

## Development

```bash
make fmt lint security test   # the gate
make golden                   # the golden files written again
```

`testdata/kayra` holds a copy of Kayra's contracts, and its golden file is
`testdata/kayra/zz_generated.go.golden`. `testdata/compute` holds a
project's contract from `infrapi-cli app init compute`, with `app add vms`
and `app add flavors --cluster`, plus properties of every kind. Its golden
file is the package `runtime/internal/computetest`, so the generator's
output compiles: the runtime's tests run against it. Read the golden files'
diff after a change.

## License

Apache 2.0, see [LICENSE](LICENSE).
