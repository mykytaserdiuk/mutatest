package cli

import (
	"io"
	"slices"
	"testing"
)

func TestParseFlags(t *testing.T) {
	o, err := parseFlags([]string{"-run", "TestX", "-mutators", "arith, logical", "./pkg/..."}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if o.run != "TestX" || !slices.Equal(o.patterns, []string{"./pkg/..."}) || o.timeoutFactor != 5 {
		t.Errorf("parseFlags = %+v", o)
	}
	cfg, err := o.config(io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Mutators, []string{"arith", "logical"}) {
		t.Errorf("mutators = %q", cfg.Mutators)
	}

	if o, _ := parseFlags(nil, io.Discard); !slices.Equal(o.patterns, []string{"./..."}) {
		t.Errorf("default patterns = %v", o.patterns)
	}
	if _, err := parseFlags([]string{"./...", "-run", "X"}, io.Discard); err == nil {
		t.Error("flags after packages accepted")
	}
	for _, bad := range [][]string{
		{"-timeout-factor", "0"},
		{"-workers", "0"},
		{"-threshold", "101"},
		{"-threshold", "-1"},
	} {
		if _, err := parseFlags(bad, io.Discard); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if o, err := parseFlags([]string{"-workers", "3", "-threshold", "80", "-json", "out.json"}, io.Discard); err != nil ||
		o.workers != 3 || o.threshold != 80 || o.jsonPath != "out.json" {
		t.Errorf("parseFlags = %+v, %v", o, err)
	}
}

func TestVerboseSetsProgressCallback(t *testing.T) {
	quiet, _ := parseFlags(nil, io.Discard)
	verbose, _ := parseFlags([]string{"-v"}, io.Discard)
	if cfg, err := quiet.config(io.Discard); err != nil || cfg.OnResult != nil {
		t.Errorf("without -v: OnResult set or error %v", err)
	}
	if cfg, err := verbose.config(io.Discard); err != nil || cfg.OnResult == nil {
		t.Errorf("with -v: OnResult not set or error %v", err)
	}
}
