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
}

// TestRunEnv checks that Config.Env reaches the test binary.
func TestRunEnv(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go test")
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module envtest\n\ngo 1.22\n",
		"env_test.go": `package envtest

import (
	"os"
	"testing"
)

func TestEnv(t *testing.T) {
	if os.Getenv("MUTATEST_RUNNER_TEST") != "on" {
		t.Fatal("variable not set")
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
	lim := Limit{Test: time.Minute, Kill: 2 * time.Minute}
	for _, tt := range []struct {
		env  []string
		want Status
	}{
		{nil, Killed},
		{[]string{"MUTATEST_RUNNER_TEST=on"}, Survived},
		{[]string{"MUTATEST_RUNNER_TEST=off"}, Killed},
	} {
		out, err := Run(context.Background(), Config{Dir: dir, Env: tt.env}, filepath.Join(dir, "overlay.json"), []string{"."}, lim)
		if err != nil {
			t.Fatal(err)
		}
		if out.Status != tt.want {
			t.Errorf("env %v: status %s, want %s", tt.env, out.Status, tt.want)
		}
	}
}

func TestParseStatus(t *testing.T) {
	for s := Killed; s <= NoTests; s++ {
		if got, ok := ParseStatus(s.String()); !ok || got != s {
			t.Errorf("ParseStatus(%q) = %v, %v", s.String(), got, ok)
		}
	}
	for _, name := range []string{"", "killed", "Status(9)", "PASS"} {
		if got, ok := ParseStatus(name); ok {
			t.Errorf("ParseStatus(%q) = %v, true; want false", name, got)
		}
	}
}
