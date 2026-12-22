package web_test

import (
	"go/ast"
	"go/parser"
	"go/token"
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
	sourcePath := filepath.Join(filepath.Dir(testFile), "handler.go")
	file, err := parser.ParseFile(token.NewFileSet(), sourcePath, nil, 0)
	require.NoError(t, err, "parse registered routes")

	pathParameters := regexp.MustCompile(`\{[^}]+\}`)
	const retroPrefix = "/retrospectives/{id}/"
	registered := 0
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "HandleFunc" {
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
		pattern, err := strconv.Unquote(patternLiteral.Value)
		require.NoError(t, err, "unquote route pattern")
		parts := strings.Fields(pattern)
		if len(parts) != 2 || !strings.HasPrefix(parts[1], retroPrefix) {
			return true
		}
		registered++
		require.Equal(t, []string{"{id}"}, pathParameters.FindAllString(parts[1], -1), "retro route must not expose entry IDs: %s", pattern)
		return true
	})
	require.NotZero(t, registered, "inspect registered retrospective routes")
}
