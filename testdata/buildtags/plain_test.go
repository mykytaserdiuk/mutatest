package buildtags

import (
	"flag"
	"fmt"
	"os"
	"testing"
)

var mode = flag.String("mode", "", "must be e2e")

// TestMain fails every run (also -test.list) whose test binary did not get
// -mode=e2e, so a run without the pass-through flags is noticed.
func TestMain(m *testing.M) {
	flag.Parse()
	if *mode != "e2e" {
		fmt.Println("missing test binary flag -mode=e2e")
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func TestDiff(t *testing.T) {
	if Diff(5, 3) != 2 {
		t.Fatal("Diff")
	}
}
