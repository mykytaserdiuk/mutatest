package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mutatest/internal/gotest"
)

func TestClassify(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want Status
	}{
		{
			name: "failing test",
			out: `{"Action":"run","Package":"p","Test":"TestX"}
{"Action":"fail","Package":"p","Test":"TestX"}
{"Action":"fail","Package":"p"}`,
			want: Killed,
		},
		{
			name: "build failure",
			out: `{"ImportPath":"p","Action":"build-output","Output":"p/x.go:3:2: undefined: y\n"}
{"ImportPath":"p","Action":"build-fail"}
{"Action":"start","Package":"p"}
{"Action":"output","Package":"p","Output":"FAIL\tp [build failed]\n"}
{"Action":"fail","Package":"p"}`,
			want: CompileError,
		},
		{
			name: "setup failure in plain output",
			out: `# p
p/x.go:3:2: undefined: y
{"Action":"output","Package":"p","Output":"FAIL\tp [setup failed]\n"}`,
			want: CompileError,
		},
		{
			name: "package failure without failing test",
			out: `{"Action":"output","Package":"p","Output":"panic: boom\n"}
{"Action":"fail","Package":"p"}`,
			want: Killed,
		},
		{
			name: "TestMain exits non-zero",
			out: `{"Action":"start","Package":"p"}
{"Action":"output","Package":"p","Output":"exit status 3\n"}
{"Action":"output","Package":"p","Output":"FAIL\tp\t0.01s\n"}
{"Action":"fail","Package":"p","Elapsed":0.01}`,
			want: Killed,
		},
		{
			name: "go command fails without any event",
			out: `go: cannot find main module, but found .git/config in /x
	to create a module there, run:
	go mod init`,
			want: Error,
		},
		{
			name: "pattern matches no package",
			out:  `{"Action":"output","Output":"go: warning: \"./nope/...\" matched no packages\n"}`,
			want: Error,
		},
		{
			name: "no output at all",
			out:  ``,
			want: Error,
		},
		{
			name: "test binary killed by a signal from outside",
			out: `{"Action":"start","Package":"p"}
{"Action":"output","Package":"p","Output":"signal: killed\n"}
{"Action":"output","Package":"p","Output":"FAIL\tp\t3.2s\n"}
{"Action":"fail","Package":"p","Elapsed":3.2}`,
			want: Error,
		},
		{
			name: "running test killed by a signal from outside",
			out: `{"Action":"start","Package":"p"}
{"Action":"run","Package":"p","Test":"TestKill"}
{"Action":"output","Package":"p","Test":"TestKill","Output":"=== RUN   TestKill\n"}
{"Action":"output","Package":"p","Test":"TestKill","Output":"signal: killed\n"}
{"Action":"output","Package":"p","Output":"FAIL\tp\t0.320s\n"}
{"Action":"fail","Package":"p","Elapsed":0.32}`,
			want: Error,
		},
		{
			name: "signal kill but a test failed before",
			out: `{"Action":"run","Package":"p","Test":"TestX"}
{"Action":"fail","Package":"p","Test":"TestX"}
{"Action":"output","Package":"p","Output":"signal: killed\n"}
{"Action":"fail","Package":"p"}`,
			want: Killed,
		},
		{
			name: "test output that merely mentions a signal",
			out: `{"Action":"run","Package":"p","Test":"TestX"}
{"Action":"output","Package":"p","Test":"TestX","Output":"    x_test.go:9: signal: killed\n"}
{"Action":"output","Package":"p","Output":"panic: boom\n"}
{"Action":"fail","Package":"p"}`,
			want: Killed,
		},
		{
			name: "go test -timeout hit",
			out: `{"Action":"output","Package":"p","Test":"TestLoop","Output":"panic: test timed out after 2s\n"}
{"Action":"output","Package":"p","Test":"TestLoop","Output":"\trunning tests:\n"}
{"Action":"output","Package":"p","Test":"TestLoop","Output":"\t\tTestLoop (2s)\n"}
{"Action":"fail","Package":"p","Test":"TestLoop"}
{"Action":"fail","Package":"p"}`,
			want: Timeout,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classify(gotest.Parse([]byte(tt.out))); got != tt.want {
				t.Errorf("classify = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPassed(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want Status
	}{
		{
			name: "passing test",
			out: `{"Action":"start","Package":"p"}
{"Action":"run","Package":"p","Test":"TestX"}
{"Action":"pass","Package":"p","Test":"TestX"}
{"Action":"pass","Package":"p"}`,
			want: Survived,
		},
		{
			name: "one package ran a test, another has no test files",
			out: `{"Action":"start","Package":"p/sub"}
{"Action":"output","Package":"p/sub","Output":"?   \tp/sub\t[no test files]\n"}
{"Action":"skip","Package":"p/sub"}
{"Action":"run","Package":"p","Test":"ExampleF"}
{"Action":"pass","Package":"p","Test":"ExampleF"}
{"Action":"pass","Package":"p"}`,
			want: Survived,
		},
		{
			name: "the only test skips itself",
			out: `{"Action":"start","Package":"p"}
{"Action":"run","Package":"p","Test":"TestIntegration"}
{"Action":"skip","Package":"p","Test":"TestIntegration"}
{"Action":"pass","Package":"p"}`,
			want: NoTests,
		},
		{
			name: "-run matches nothing",
			out: `{"Action":"start","Package":"p"}
{"Action":"output","Package":"p","Output":"testing: warning: no tests to run\n"}
{"Action":"output","Package":"p","Output":"ok  \tp\t0.1s [no tests to run]\n"}
{"Action":"pass","Package":"p"}`,
			want: NoTests,
		},
		{
			name: "no test files",
			out: `{"Action":"start","Package":"p"}
{"Action":"output","Package":"p","Output":"?   \tp\t[no test files]\n"}
{"Action":"skip","Package":"p"}`,
			want: NoTests,
		},
		{
			name: "no output at all",
			out:  ``,
			want: NoTests,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := passed(gotest.Parse([]byte(tt.out))); got != tt.want {
				t.Errorf("passed = %v, want %v", got, tt.want)
			}
		})
	}
	if got := NoTests.String(); got != "NO_TESTS" {
		t.Errorf("NoTests.String() = %q", got)
	}
	if got := Error.String(); got != "ERROR" {
		t.Errorf("Error.String() = %q", got)
	}
}

// TestKilled classifies a run that hit the hard kill limit: TIMEOUT only
// with evidence that a test ran or go test's own -timeout fired.
func TestKilled(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want Status
	}{
		{
			name: "killed during the build",
			out:  `{"ImportPath":"p","Action":"build-output","Output":"# p\n"}`,
			want: Error,
		},
		{
			name: "killed before any output",
			out:  ``,
			want: Error,
		},
		{
			name: "killed in a package start without a test",
			out:  `{"Action":"start","Package":"p"}`,
			want: Error,
		},
		{
			name: "killed while a test runs",
			out: `{"Action":"start","Package":"p"}
{"Action":"run","Package":"p","Test":"TestLoop"}
{"Action":"output","Package":"p","Test":"TestLoop","Output":"=== RUN   TestLoop\n"}`,
			want: Timeout,
		},
		{
			name: "go test -timeout fired before the kill",
			out:  `{"Action":"output","Package":"p","Output":"panic: test timed out after 2s\n"}`,
			want: Timeout,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := killed(gotest.Parse([]byte(tt.out))); got != tt.want {
				t.Errorf("killed = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestRunError runs go test for real: a go command failure, a test binary
// killed from outside and a hard kill before any test started are ERROR,
// not KILLED or TIMEOUT; a failing TestMain stays KILLED.
func TestRunError(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go test")
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module errtest\n\ngo 1.22\n",
		"x_test.go": `package errtest

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("MUTATEST_RUNNER_TEST") == "exit" {
		os.Exit(3)
	}
	os.Exit(m.Run())
}

func TestX(t *testing.T) {
	if os.Getenv("MUTATEST_RUNNER_TEST") == "kill" {
		p, _ := os.FindProcess(os.Getpid())
		_ = p.Kill()
	}
}
`,
		"overlay.json": `{"Replace":{}}`,
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	overlay := filepath.Join(dir, "overlay.json")
	lim := Limit{Test: time.Minute, Kill: 2 * time.Minute}
	for _, tt := range []struct {
		name    string
		overlay string
		env     string
		lim     Limit
		want    Status
	}{
		{"passing", overlay, "", lim, Survived},
		{"TestMain exits non-zero", overlay, "exit", lim, Killed},
		{"overlay file missing", filepath.Join(dir, "missing.json"), "", lim, Error},
		{"test binary killed from outside", overlay, "kill", lim, Error},
		{"hard kill before any test", overlay, "", Limit{Test: time.Minute, Kill: time.Millisecond}, Error},
	} {
		cfg := Config{Dir: dir, Env: []string{"MUTATEST_RUNNER_TEST=" + tt.env}}
		out, err := Run(context.Background(), cfg, tt.overlay, []string{"."}, tt.lim)
		if err != nil {
			t.Fatal(err)
		}
		if out.Status != tt.want {
			t.Errorf("%s: status %s, want %s\n%s", tt.name, out.Status, tt.want, gotest.Text(out.Events))
		}
	}
}
