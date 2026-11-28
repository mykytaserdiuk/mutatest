package gotest

import (
	"slices"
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

func TestTestsRan(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want bool
	}{
		{"test run", run, true},
		{"no tests to run", `{"Action":"start","Package":"p"}
{"Action":"output","Package":"p","Output":"testing: warning: no tests to run\n"}
{"Action":"pass","Package":"p"}`, false},
		{"package-level run event only", `{"Action":"run","Package":"p"}`, false},
		{"plain output naming a test", "=== RUN   TestX\n", false},
		{"empty", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := TestsRan(Parse([]byte(tt.out))); got != tt.want {
				t.Errorf("TestsRan = %v, want %v", got, tt.want)
			}
		})
	}
}
