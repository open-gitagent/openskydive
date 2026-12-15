// The format's own example: a whole workflow, as a person or a model
// learning the format reads it.

package workflows

import _ "embed"

//go:embed testdata/bank-account.yaml
var example string

// Example is a whole workflow file that keeps every rule of the format:
// its inputs, a for_each over rows, each kind of step, targets with rows
// and containers, and checks before and after a save. Parse reads it, as
// the package's tests prove.
func Example() string { return example }
