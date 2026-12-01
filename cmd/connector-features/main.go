// Command connector-features prints this build's feature list (internal/features), one name per line: the FEATURES
// asset the release workflow publishes and lists in SHA256SUMS, which `digi-mcp link pin <tag>` signs (digi-mcp G-240).
// Never released: the workflow runs it from the tagged source.
package main

import (
	"fmt"
	"os"

	"github.com/digitrade-e/digi-erp-connector/internal/features"
)

func main() {
	if len(os.Args) > 1 {
		fmt.Fprintln(os.Stderr, "usage: connector-features > FEATURES")
		os.Exit(2)
	}
	if _, err := os.Stdout.Write(features.File()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
