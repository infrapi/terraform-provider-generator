// Package computetest holds the generator's output for
// testdata/compute/compute-v1.yaml, an infrapi-cli app init project's
// contract: the runtime's tests run its definitions, and the generator's
// compare it with what it writes (go test -update writes it again).
package computetest

// Resources and DataSources are the definitions, for the runtime's tests.
var (
	Resources   = resourceDefs
	DataSources = dataSourceDefs
	Roots       = apiRoots
)
