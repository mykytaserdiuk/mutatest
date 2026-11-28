package mutant

import (
	"go/ast"
	"go/token"
	"slices"
	"strings"

	"mutatest/internal/mutator"
)

// Directives understood in source comments:
//
//	x := a + b //mutatest:ignore              ignore every mutant on this line
//	x := a + b //mutatest:ignore arith        ignore only these mutators (comma-separated)
//	//mutatest:ignore                         on its own line: applies to the next line
//	//mutatest:ignore-file                    ignore the whole file
//
// Text after the directive that is not a list of known mutator IDs is
// treated as a free-form reason, e.g. "//mutatest:ignore equivalent mutant".
const (
	ignoreDirective     = "//mutatest:ignore"
	ignoreFileDirective = "//mutatest:ignore-file"
)

type ignores struct {
	file bool
	all  map[int]bool     // line -> every mutator ignored
	ids  map[int][]string // line -> ignored mutator IDs
}

func (ig ignores) match(line int, mutatorID string) bool {
	return ig.file || ig.all[line] || slices.Contains(ig.ids[line], mutatorID)
}

func parseIgnores(fset *token.FileSet, f *ast.File, src []byte) ignores {
	ig := ignores{all: make(map[int]bool), ids: make(map[int][]string)}
	known := mutator.IDs()
	for _, group := range f.Comments {
		for _, c := range group.List {
			fields := strings.Fields(c.Text)
			if len(fields) == 0 {
				continue
			}
			switch fields[0] {
			case ignoreFileDirective:
				ig.file = true
			case ignoreDirective:
				pos := fset.Position(c.Pos())
				line := pos.Line
				if aloneOnLine(src, pos.Offset) {
					line++
				}
				if ids := mutatorIDs(fields[1:], known); ids != nil {
					ig.ids[line] = append(ig.ids[line], ids...)
				} else {
					ig.all[line] = true
				}
			}
		}
	}
	return ig
}

// mutatorIDs returns the IDs in the first argument if all of them are known
// mutator IDs, or nil (meaning "all mutators").
func mutatorIDs(args, known []string) []string {
	if len(args) == 0 {
		return nil
	}
	ids := strings.Split(args[0], ",")
	for _, id := range ids {
		if !slices.Contains(known, id) {
			return nil
		}
	}
	return ids
}

// aloneOnLine reports whether only whitespace precedes offset on its line.
func aloneOnLine(src []byte, offset int) bool {
	for i := offset - 1; i >= 0 && src[i] != '\n'; i-- {
		if src[i] != ' ' && src[i] != '\t' {
			return false
		}
	}
	return true
}
