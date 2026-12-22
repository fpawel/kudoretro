package web_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRetrospectiveRoutesOnlyExposeRetroIDInPath(t *testing.T) {
	t.Parallel()

	_, testFile, _, ok := runtime.Caller(0)
	require.True(t, ok, "locate route test file")
	packageDir := filepath.Dir(testFile)
	entries, err := os.ReadDir(packageDir)
	require.NoError(t, err, "read web package files")

	pathParameters := regexp.MustCompile(`\{[^}]+\}`)
	const retroPrefix = "/retrospectives/{id}/"
	registered := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(token.NewFileSet(), filepath.Join(packageDir, entry.Name()), nil, 0)
		require.NoError(t, parseErr, "parse routes in %s", entry.Name())
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (selector.Sel.Name != "HandleFunc" && selector.Sel.Name != "Handle") {
				return true
			}
			mux, ok := selector.X.(*ast.Ident)
			if !ok || mux.Name != "mux" {
				return true
			}
			patternLiteral, ok := call.Args[0].(*ast.BasicLit)
			if !ok {
				return true
			}
			pattern, unquoteErr := strconv.Unquote(patternLiteral.Value)
			require.NoError(t, unquoteErr, "unquote route pattern")
			parts := strings.Fields(pattern)
			if len(parts) != 2 || !strings.HasPrefix(parts[1], retroPrefix) {
				return true
			}
			registered++
			require.Equal(t, []string{"{id}"}, pathParameters.FindAllString(parts[1], -1), "retro route must not expose entry IDs: %s (%s)", pattern, entry.Name())
			return true
		})
	}
	require.NotZero(t, registered, "inspect registered retrospective routes")
}
