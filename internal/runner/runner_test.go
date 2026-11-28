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
