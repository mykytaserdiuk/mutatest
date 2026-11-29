package gotest

import (
	"slices"
	"sort"
	"testing"
	"time"
)

const run = `{"Action":"start","Package":"example.com/a"}
{"Action":"run","Package":"example.com/a","Test":"TestX"}
{"Action":"output","Package":"example.com/a","Test":"TestX","Output":"=== RUN   TestX\n"}
{"Action":"output","Package":"example.com/a","Test":"TestX","Output":"--- PASS: TestX (0.00s)\n"}
{"Action":"pass","Package":"example.com/a","Test":"TestX","Elapsed":0.001}
{"Action":"output","Package":"example.com/a","Output":"ok  \texample.com/a\t0.250s\n"}
{"Action":"pass","Package":"example.com/a","Elapsed":0.25}
# plain stderr line
`

func TestParseAndText(t *testing.T) {
	evs := Parse([]byte(run))
	if len(evs) != 8 {
		t.Fatalf("got %d events, want 8", len(evs))
	}
	if last := evs[len(evs)-1]; last.Action != Stderr || last.Output != "# plain stderr line\n" {
		t.Errorf("non-JSON line parsed as %+v", last)
	}
	want := "=== RUN   TestX\n--- PASS: TestX (0.00s)\nok  \texample.com/a\t0.250s\n# plain stderr line\n"
	if got := Text(evs); got != want {
		t.Errorf("Text = %q, want %q", got, want)
	}
}

func TestPackageTimes(t *testing.T) {
	got := PackageTimes(Parse([]byte(run)))
	if len(got) != 1 || got["example.com/a"] != 250*time.Millisecond {
		t.Errorf("PackageTimes = %v", got)
	}
}

func TestTestTimes(t *testing.T) {
	evs := Parse([]byte(run + `{"Action":"pass","Package":"example.com/a","Test":"TestX/sub","Elapsed":0.5}
{"Action":"skip","Package":"example.com/b","Test":"TestS","Elapsed":0.002}
{"Action":"output","Package":"example.com/b","Test":"TestS","Output":"x\n"}
`))
	got := TestTimes(evs)
	if len(got) != 2 || len(got["example.com/a"]) != 1 || got["example.com/a"]["TestX"] != time.Millisecond ||
		got["example.com/b"]["TestS"] != 2*time.Millisecond {
		t.Errorf("TestTimes = %v", got)
	}
}

func TestTimedOut(t *testing.T) {
	out := `{"Action":"output","Package":"p","Test":"TestHang","Output":"panic: test timed out after 2s\n"}
{"Action":"output","Package":"p","Test":"TestHang","Output":"\trunning tests:\n"}
{"Action":"output","Package":"p","Test":"TestHang","Output":"\t\tTestHang (2s)\n"}
{"Action":"output","Package":"p","Test":"TestHang","Output":"\t\tTestOther (2s)\n"}
{"Action":"output","Package":"p","Test":"TestHang","Output":"\n"}
{"Action":"output","Package":"p","Test":"TestHang","Output":"goroutine 1 [running]:\n"}
{"Action":"fail","Package":"p","Elapsed":2.01}`
	to, running := TimedOut(Parse([]byte(out)))
	if !to || !slices.Equal(running, []string{"TestHang", "TestOther"}) {
		t.Errorf("TimedOut = %v, %v", to, running)
	}
	if to, _ := TimedOut(Parse([]byte(run))); to {
		t.Error("passing run reported as timed out")
	}
}

func TestTestedPackages(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want []string
	}{
		{"test run", run, []string{"example.com/a"}},
		{"no tests to run", `{"Action":"start","Package":"p"}
{"Action":"output","Package":"p","Output":"testing: warning: no tests to run\n"}
{"Action":"pass","Package":"p"}`, nil},
		{"package-level run event only", `{"Action":"run","Package":"p"}`, nil},
		{"plain output naming a test", "=== RUN   TestX\n", nil},
		{"empty", "", nil},
		{"only test skips itself", `{"Action":"run","Package":"p","Test":"TestX"}
{"Action":"skip","Package":"p","Test":"TestX"}
{"Action":"pass","Package":"p"}`, nil},
		{"failing test counts", `{"Action":"run","Package":"p","Test":"TestX"}
{"Action":"fail","Package":"p","Test":"TestX"}
{"Action":"fail","Package":"p"}`, []string{"p"}},
		{"every subtest skips, parent passes", `{"Action":"run","Package":"p","Test":"TestP"}
{"Action":"run","Package":"p","Test":"TestP/a"}
{"Action":"skip","Package":"p","Test":"TestP/a"}
{"Action":"run","Package":"p","Test":"TestP/b"}
{"Action":"skip","Package":"p","Test":"TestP/b"}
{"Action":"pass","Package":"p","Test":"TestP"}`, nil},
		{"one subtest passes", `{"Action":"run","Package":"p","Test":"TestP"}
{"Action":"run","Package":"p","Test":"TestP/a"}
{"Action":"skip","Package":"p","Test":"TestP/a"}
{"Action":"run","Package":"p","Test":"TestP/b/c"}
{"Action":"pass","Package":"p","Test":"TestP/b/c"}
{"Action":"pass","Package":"p","Test":"TestP"}`, []string{"p"}},
		// -run 'TestP/none$': the parent body runs, no subtest matches.
		{"parent without matching subtest", `{"Action":"run","Package":"p","Test":"TestP"}
{"Action":"pass","Package":"p","Test":"TestP"}`, []string{"p"}},
		{"example without subtests", `{"Action":"run","Package":"p","Test":"ExampleF"}
{"Action":"pass","Package":"p","Test":"ExampleF"}`, []string{"p"}},
		{"per package", `{"Action":"run","Package":"a","Test":"TestA"}
{"Action":"pass","Package":"a","Test":"TestA"}
{"Action":"pass","Package":"a"}
{"Action":"output","Package":"c","Output":"testing: warning: no tests to run\n"}
{"Action":"pass","Package":"c"}
{"Action":"run","Package":"d","Test":"TestD"}
{"Action":"skip","Package":"d","Test":"TestD"}
{"Action":"pass","Package":"d"}`, []string{"a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evs := Parse([]byte(tt.out))
			got := TestedPackages(evs)
			var names []string
			for p := range got {
				names = append(names, p)
			}
			sort.Strings(names)
			if !slices.Equal(names, tt.want) {
				t.Errorf("TestedPackages = %v, want %v", names, tt.want)
			}
			if ran := TestsRan(evs); ran != (len(tt.want) > 0) {
				t.Errorf("TestsRan = %v, want %v", ran, len(tt.want) > 0)
			}
		})
	}
}
