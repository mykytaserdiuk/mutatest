// Command mutatest runs mutation tests for Go packages. Mutants are injected
// with `go test -overlay`, so the source tree is never modified.
package main

import (
	"os"

	"mutatest/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], os.Stdout, os.Stderr))
}
