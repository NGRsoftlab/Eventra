package architecture_test

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func TestDependencyDirections(t *testing.T) {
	root := projectRoot(t)
	var violations []string
	for _, tree := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, tree), func(filename string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() || filepath.Ext(filename) != ".go" || strings.HasSuffix(filename, "_test.go") {
				return nil
			}
			relative, err := filepath.Rel(root, filename)
			if err != nil {
				return err
			}
			fileSet := token.NewFileSet()
			source, err := parser.ParseFile(fileSet, filename, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			packageDir := filepath.ToSlash(filepath.Dir(relative))
			for _, spec := range source.Imports {
				importPath, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					return err
				}
				if reason := forbiddenDependency(packageDir, importPath); reason != "" {
					line := fileSet.Position(spec.Pos()).Line
					violations = append(violations, fmt.Sprintf("%s:%d imports %s: %s", filepath.ToSlash(relative), line, importPath, reason))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("scan %s: %v", tree, err)
		}
	}
	if len(violations) == 0 {
		return
	}
	sort.Strings(violations)
	t.Fatalf("dependency direction violations:\n%s", strings.Join(violations, "\n"))
}

func projectRoot(t *testing.T) string {
	t.Helper()
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve test filename")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
}

func forbiddenDependency(packageDir string, importPath string) string {
	switch {
	case inTree(packageDir, "internal/domain"):
		if importPath == "net/http" || importPath == "database/sql" || inTree(importPath, "epsgen/internal/adapter") || inTree(importPath, "epsgen/internal/usecase") {
			return "domain must not depend on transport, storage, adapters, or use cases"
		}
	case inTree(packageDir, "internal/usecase"):
		if importPath == "net/http" || importPath == "database/sql" || inTree(importPath, "epsgen/internal/adapter") {
			return "use cases must not depend on transport, storage, or adapters"
		}
	case inTree(packageDir, "internal/adapter/http"):
		if inTree(importPath, "epsgen/internal/adapter/postgres") {
			return "HTTP adapters must not depend on Postgres adapters"
		}
	}
	if importPath == "epsgen/internal/app" && packageDir != "cmd/epsgen" {
		return "the composition root may only be imported by cmd/epsgen"
	}
	return ""
}

func inTree(value string, root string) bool {
	return value == root || strings.HasPrefix(value, root+"/")
}
