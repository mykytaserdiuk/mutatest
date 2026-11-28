package runner

import (
	"testing"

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
