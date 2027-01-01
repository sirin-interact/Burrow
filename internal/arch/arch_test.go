// Package arch holds the test that keeps the packages apart as docs/architecture.md describes.
package arch

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/sirin-interact/burrow/"

// rules names what a package may import of this module. The longest matching prefix wins, and its own subtree is always allowed.
// A package without a rule fails the test.
var rules = map[string][]string{
	"cmd/burrow": {"internal"},
	"tools":      {"internal"},

	"internal/arch":         {},
	"internal/platform":     {},
	"internal/domain":       {},
	"internal/api":          {"internal/domain"},
	"internal/proto/wire":   {"internal/domain", "internal/platform"},
	"internal/proto/crypt":  {"internal/domain", "internal/platform"},
	"internal/proto/frame":  {"internal/proto/wire", "internal/domain", "internal/platform"},
	"internal/proto/table":  {"internal/proto/wire", "internal/domain"},
	"internal/proto/packet": {"internal/proto/wire", "internal/proto/table", "internal/domain"},
	"internal/auth":         {"internal/proto/wire", "internal/proto/crypt", "internal/domain", "internal/platform"},
	"internal/leg":          {"internal/proto", "internal/domain", "internal/platform"},
	"internal/gate":         {"internal/leg", "internal/auth", "internal/proto", "internal/api", "internal/domain", "internal/platform"},
	"internal/session":      {"internal/leg", "internal/auth", "internal/proto", "internal/api", "internal/domain", "internal/platform"},
	"internal/proxy":        {"internal/gate", "internal/session", "internal/leg", "internal/auth", "internal/proto", "internal/config", "internal/api", "internal/domain", "internal/platform"},
	"internal/host":         {"internal/api", "internal/domain", "internal/platform"},
	"internal/host/ring":    {"internal/platform"},
	"internal/host/gen":     {"internal/host/ring", "internal/api", "internal/domain", "internal/platform"},
	"internal/road":         {"internal/leg", "internal/host/ring", "internal/host/gen", "internal/proto", "internal/domain", "internal/platform"},
	"internal/config":       {"internal/domain", "internal/platform"},
	"internal/scan":         {"internal/domain", "internal/platform"},
	"internal/console":      {"internal/domain", "internal/platform"},
	"internal/cli":          {"internal/domain", "internal/platform"},
	"internal/provision":    {"internal/domain", "internal/platform"},
	"internal/update":       {"internal/domain", "internal/platform"},
	"internal/testkit":      {"internal/proto", "internal/domain", "internal/platform"},
}

// unsafeOK lists the only packages that may import unsafe.
var unsafeOK = []string{"internal/platform", "internal/host/ring", "internal/proto/crypt"}

func inside(pkg, prefix string) bool { return pkg == prefix || strings.HasPrefix(pkg, prefix+"/") }

func rule(pkg string) (own string, allowed []string) {
	for prefix := range rules {
		if inside(pkg, prefix) && len(prefix) > len(own) {
			own = prefix
		}
	}
	return own, rules[own]
}

// problem says what is wrong with an import, or nothing.
func problem(pkg, imported string) string {
	own, allowed := rule(pkg)
	local, isLocal := strings.CutPrefix(imported, module)
	switch {
	case own == "":
		return pkg + " has no rule"
	case isLocal && !inside(local, own) && !slices.ContainsFunc(allowed, func(a string) bool { return inside(local, a) }):
		return pkg + " must not import " + local
	case !isLocal && inside(pkg, "internal/domain") && strings.Contains(strings.Split(imported, "/")[0], "."):
		return pkg + " must not import " + imported + " of somebody else"
	case imported == "unsafe" && !slices.ContainsFunc(unsafeOK, func(a string) bool { return inside(pkg, a) }):
		return pkg + " must not import unsafe"
	}
	return ""
}

func TestProblem(t *testing.T) {
	for _, c := range []struct {
		pkg, imported string
		ok            bool
	}{
		{"cmd/burrow", module + "internal/proxy", true},
		{"internal/host", module + "internal/host/ring", true},
		{"internal/road", module + "internal/host/ring", true},
		{"internal/road", module + "internal/host/gen", true},
		{"internal/road", module + "internal/host", false},
		{"internal/host/ring", module + "internal/host", false},
		{"internal/session", module + "internal/host", false},
		{"internal/host", module + "internal/session", false},
		{"internal/domain/text", "golang.org/x/text", false},
		{"internal/domain/text", "strings", true},
		{"internal/host/ring", "unsafe", true},
		{"internal/leg", "unsafe", false},
		{"internal/surprise", "strings", false},
	} {
		if got := problem(c.pkg, c.imported); (got == "") != c.ok {
			t.Errorf("problem(%q, %q) = %q", c.pkg, c.imported, got)
		}
	}
}

func TestImports(t *testing.T) {
	root := filepath.Join("..", "..")
	seen := 0
	for _, dir := range []string{"cmd", "internal", "tools"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if d == nil { // the folder is not there yet
					return nil
				}
				return err
			}
			if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			seen++
			for _, spec := range file.Imports {
				imported, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					return err
				}
				if wrong := problem(path.Dir(filepath.ToSlash(rel)), imported); wrong != "" {
					t.Error(wrong)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if seen == 0 {
		t.Fatal("found no source files")
	}
}
