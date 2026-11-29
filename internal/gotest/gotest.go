// Package gotest parses the output of `go test -json`.
package gotest

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"time"
)

// Event is one line of `go test -json` output (see `go doc test2json`).
type Event struct {
	Action     string
	Package    string
	ImportPath string // set on build-output / build-fail events
	Test       string
	Output     string
	Elapsed    float64 // seconds, on pass/fail events
}

// Stderr is the Action given to lines that are not JSON events, such as
// plain error output of the go command.
const Stderr = "stderr"

// Parse parses `go test -json` output. Non-JSON lines become events with
// Action Stderr, so no output is lost.
func Parse(raw []byte) []Event {
	var evs []Event
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 16<<20)
	for sc.Scan() {
		line := sc.Bytes()
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		if trimmed[0] == '{' {
			var ev Event
			if json.Unmarshal(trimmed, &ev) == nil {
				evs = append(evs, ev)
				continue
			}
		}
		evs = append(evs, Event{Action: Stderr, Output: string(line) + "\n"})
	}
	return evs
}

// HasOutput reports whether ev carries printable output.
func (ev Event) HasOutput() bool {
	return ev.Action == "output" || ev.Action == "build-output" || ev.Action == Stderr
}

// Text reassembles the human-readable output of a run.
func Text(evs []Event) string {
	var b strings.Builder
	for _, ev := range evs {
		if ev.HasOutput() {
			b.WriteString(ev.Output)
		}
	}
	return b.String()
}

// PackageTimes returns the test run time of each package (without build
// time), taken from the package-level pass/fail events.
func PackageTimes(evs []Event) map[string]time.Duration {
	out := make(map[string]time.Duration)
	for _, ev := range evs {
		if ev.Test == "" && ev.Package != "" && (ev.Action == "pass" || ev.Action == "fail") {
			out[ev.Package] = time.Duration(ev.Elapsed * float64(time.Second))
		}
	}
	return out
}

// TestTimes returns the run time of every top-level test (no subtests)
// per package, taken from its pass/fail/skip event.
func TestTimes(evs []Event) map[string]map[string]time.Duration {
	out := make(map[string]map[string]time.Duration)
	for _, ev := range evs {
		if ev.Test == "" || strings.Contains(ev.Test, "/") || ev.Package == "" {
			continue
		}
		if ev.Action != "pass" && ev.Action != "fail" && ev.Action != "skip" {
			continue
		}
		m := out[ev.Package]
		if m == nil {
			m = make(map[string]time.Duration)
			out[ev.Package] = m
		}
		m[ev.Test] = time.Duration(ev.Elapsed * float64(time.Second))
	}
	return out
}

// TestsRan reports whether at least one test of any package actually ran
// (see TestedPackages). A passing go test without one (-run matches
// nothing, no test files, every test skipped, TestMain without m.Run)
// proves nothing about the code under test.
func TestsRan(evs []Event) bool {
	return len(TestedPackages(evs)) > 0
}

// TestedPackages returns the packages in which at least one test actually
// ran: a test, example or fuzz seed without subtests (a leaf) that ended in
// "pass" or "fail". Skipped tests do not count. A parent test counts through
// its subtests; without any subtest event (e.g. -run 'TestP/none$') it is a
// leaf itself, because its body ran and could have failed.
func TestedPackages(evs []Event) map[string]bool {
	type key struct{ pkg, test string }
	ended := make(map[key]string) // last pass/fail/skip of each test
	var started []key
	for _, ev := range evs {
		if ev.Test == "" {
			continue
		}
		k := key{ev.Package, ev.Test}
		switch ev.Action {
		case "run":
			started = append(started, k)
		case "pass", "fail", "skip":
			ended[k] = ev.Action
		}
	}
	parent := make(map[key]bool)
	for _, k := range started {
		for name := k.test; ; {
			i := strings.LastIndexByte(name, '/')
			if i < 0 {
				break
			}
			name = name[:i]
			parent[key{k.pkg, name}] = true
		}
	}
	out := make(map[string]bool)
	for k, action := range ended {
		if !parent[k] && (action == "pass" || action == "fail") {
			out[k.pkg] = true
		}
	}
	return out
}

const timeoutPanic = "panic: test timed out after"

// TimedOut reports whether a test binary hit its -timeout, and the tests
// that were still running according to Go's panic message.
func TimedOut(evs []Event) (bool, []string) {
	text := Text(evs)
	i := strings.Index(text, timeoutPanic)
	if i < 0 {
		return false, nil
	}
	var running []string
	inList := false
	for _, line := range strings.Split(text[i:], "\n")[1:] {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "running tests:":
			inList = true
		case inList && strings.HasPrefix(line, "\t\t") && trimmed != "":
			name, _, _ := strings.Cut(trimmed, " (")
			running = append(running, name)
		case inList:
			return true, running
		}
	}
	return true, running
}
