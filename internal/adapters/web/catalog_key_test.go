package web

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/fpawel/kudoretro/internal/i18n"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestControlHintKeysExistInCatalog(t *testing.T) {
	t.Parallel()

	catalogKeys := makeCatalogKeySet()
	for hintName, hint := range controlHints {
		if _, ok := catalogKeys[hint.TitleKey]; !ok {
			t.Errorf("control hint %q has unknown title key %q", hintName, hint.TitleKey)
		}
		if _, ok := catalogKeys[hint.TextKey]; !ok {
			t.Errorf("control hint %q has unknown text key %q", hintName, hint.TextKey)
		}
	}
}

func TestWebErrorKeysExistInCatalog(t *testing.T) {
	t.Parallel()

	files, err := os.ReadDir(".")
	require.NoError(t, err)
	catalogKeys := makeCatalogKeySet()
	fileSet := token.NewFileSet()
	var missing []string

	for _, entry := range files {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}

		path := filepath.Clean(entry.Name())
		parsed, err := parser.ParseFile(fileSet, path, nil, 0)
		require.NoError(t, err, "parse %s", path)
		ast.Inspect(parsed, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			key, err := strconv.Unquote(literal.Value)
			require.NoError(t, err, "%s: unquote %s", path, literal.Value)
			// Имя шаблона error.html не является ключом перевода.
			if !strings.HasPrefix(key, "error.") || len(key) == len("error.") || key == "error.html" {
				return true
			}
			if _, ok := catalogKeys[key]; !ok {
				missing = append(missing, fmt.Sprintf("%s: %s", path, key))
			}
			return true
		})
	}
	assert.Empty(t, missing, "web error keys missing from i18n.Catalog: %s", strings.Join(missing, ", "))
}

func makeCatalogKeySet() map[string]struct{} {
	keys := make(map[string]struct{}, len(i18n.Catalog))
	for _, entry := range i18n.Catalog {
		keys[entry.Key] = struct{}{}
	}
	return keys
}
