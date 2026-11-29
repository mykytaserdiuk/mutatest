package gotest

import (
	"slices"
	"strings"
	"testing"
)

func TestParseFlags(t *testing.T) {
	tests := []struct {
		name                      string
		args                      []string
		build, list, test, binary []string
	}{
		{name: "empty", args: []string{}},
		{name: "nil", args: nil},
		{
			name:  "build flags, separate and inline values",
			args:  []string{"-tags", "unit", "-race", "-ldflags=-X=main.v=1", "-p", "2", "-a"},
			build: []string{"-tags=unit", "-race", "-ldflags=-X=main.v=1", "-p=2", "-a"},
			list:  []string{"-tags=unit", "-race", "-ldflags=-X=main.v=1"},
		},
		{
			name:  "double dash forms",
			args:  []string{"--tags=a,b", "--gcflags", "all=-N", "--short"},
			build: []string{"-tags=a,b", "-gcflags=all=-N"},
			list:  []string{"-tags=a,b", "-gcflags=all=-N"},
			test:  []string{"-short"},
		},
		{
			name:  "all go list flags",
			args:  []string{"-mod=mod", "-modfile=x.mod", "-msan", "-asan", "-trimpath", "-pgo=off", "-buildvcs=false", "-asmflags=-x"},
			build: []string{"-mod=mod", "-modfile=x.mod", "-msan", "-asan", "-trimpath", "-pgo=off", "-buildvcs=false", "-asmflags=-x"},
			list:  []string{"-mod=mod", "-modfile=x.mod", "-msan", "-asan", "-trimpath", "-pgo=off", "-buildvcs=false", "-asmflags=-x"},
		},
		{
			name:  "build flags not for go list",
			args:  []string{"-toolexec", "echo", "-work", "-x", "-modcacherw"},
			build: []string{"-toolexec=echo", "-work", "-x", "-modcacherw"},
		},
		{
			name: "test flags, also in -test. form",
			args: []string{"-cpu", "1,2", "-shuffle=on", "-test.parallel=3", "-failfast", "-benchtime", "1x"},
			test: []string{"-cpu=1,2", "-shuffle=on", "-parallel=3", "-failfast", "-benchtime=1x"},
		},
		{
			name:   "unknown flags belong to the test binary",
			args:   []string{"-myflag=x", "-mode", "e2e", "-verbose", "-short"},
			binary: []string{"-myflag=x", "-mode", "e2e", "-verbose"},
			test:   []string{"-short"},
		},
		{
			name:   "-args passes the rest verbatim",
			args:   []string{"-race", "-args", "-v", "pos", "-run=x", "--"},
			build:  []string{"-race"},
			list:   []string{"-race"},
			binary: []string{"-v", "pos", "-run=x", "--"},
		},
		{name: "--args", args: []string{"--args", "a"}, binary: []string{"a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := ParseFlags(tt.args)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(f.Raw, tt.args) || !slices.Equal(f.Build, tt.build) || !slices.Equal(f.List, tt.list) ||
				!slices.Equal(f.Test, tt.test) || !slices.Equal(f.Binary, tt.binary) {
				t.Errorf("ParseFlags(%q) = %+v", tt.args, f)
			}
		})
	}
}

func TestParseFlagsRejected(t *testing.T) {
	tests := []struct {
		args []string
		want string // part of the error
	}{
		{[]string{"-count=2"}, "-count=1"},
		{[]string{"-count", "2"}, "-count=1"},
		{[]string{"--count=2"}, "-count=1"},
		{[]string{"-test.count=2"}, "-count=1"},
		{[]string{"-json"}, "-json"},
		{[]string{"--json"}, "-json"},
		{[]string{"-overlay=x.json"}, "-overlay"},
		{[]string{"-timeout", "5s"}, "mutatest's -timeout"},
		{[]string{"-cover"}, "coverage"},
		{[]string{"-covermode=set"}, "coverage"},
		{[]string{"-coverpkg=./..."}, "coverage"},
		{[]string{"-coverprofile", "c.out"}, "coverage"},
		{[]string{"-c"}, "test binaries"},
		{[]string{"-o", "x"}, "test binaries"},
		{[]string{"-exec", "x"}, "runs the test binaries"},
		{[]string{"-run", "X"}, "mutatest's -run"},
		{[]string{"-test.run=X"}, "mutatest's -run"},
		{[]string{"-skip=X"}, "mutatest's -skip"},
		{[]string{"-v"}, "mutatest's -v"},
		{[]string{"-test.v=test2json"}, "mutatest's -v"},
		{[]string{"-list=."}, "lists the tests"},
		{[]string{"-fuzz=F"}, "fuzzing"},
		{[]string{"-bench=."}, "benchmarks"},
		{[]string{"-vet=off"}, "go vet"},
		{[]string{"-n"}, "no tests"},
		{[]string{"-C", "dir"}, "mutatest's -C"},
		{[]string{"-cpuprofile=x"}, "profiles"},
		{[]string{"-trace=x"}, "traces"},
		{[]string{"-args", "-test.timeout=1s"}, "after -args"},
		{[]string{"-args", "--test.count=3"}, "after -args"},
		{[]string{"./pkg"}, "packages go before --"},
		{[]string{"-race", "true"}, "unexpected argument"},
		{[]string{"-"}, "unexpected argument"},
		{[]string{"---race"}, "unexpected argument"},
		{[]string{"-race", "--"}, "second --"},
		{[]string{"-tags"}, "needs a value"},
		{[]string{"-short", "-cpu"}, "needs a value"},
	}
	for _, tt := range tests {
		_, err := ParseFlags(tt.args)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("ParseFlags(%q) = %v, want error containing %q", tt.args, err, tt.want)
		}
	}
}

func TestFlagsArgs(t *testing.T) {
	f, err := ParseFlags([]string{"-tags", "unit", "-short", "-mode=e2e", "-args", "pos"})
	if err != nil {
		t.Fatal(err)
	}
	before, after := f.GoTestArgs()
	if !slices.Equal(before, []string{"-tags=unit", "-short"}) || !slices.Equal(after, []string{"-args", "-mode=e2e", "pos"}) {
		t.Errorf("GoTestArgs = %q, %q", before, after)
	}
	if got := f.BinaryArgs(); !slices.Equal(got, []string{"-test.short", "-mode=e2e", "pos"}) {
		t.Errorf("BinaryArgs = %q", got)
	}
	if !f.HasBuildFlag("tags") || f.HasBuildFlag("race") {
		t.Error("HasBuildFlag")
	}
	var none Flags
	if before, after := none.GoTestArgs(); before != nil || after != nil || none.BinaryArgs() != nil {
		t.Errorf("empty Flags: %q %q %q", before, after, none.BinaryArgs())
	}
	if slices.Contains(RejectedFlags(), "tags") || !slices.Contains(RejectedFlags(), "count") || !slices.IsSorted(RejectedFlags()) {
		t.Errorf("RejectedFlags = %q", RejectedFlags())
	}
}
