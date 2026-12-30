package web

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"mime"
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

func TestWebCatalogKeyLiteralsExistInCatalog(t *testing.T) {
	t.Parallel()

	files, err := os.ReadDir(".")
	require.NoError(t, err)
	catalogKeys := makeCatalogKeySet()
	catalogPrefixes := makeCatalogKeyPrefixSet()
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
			prefix, suffix, hasDot := strings.Cut(key, ".")
			if !hasDot || suffix == "" {
				return true
			}
			if _, ok := catalogPrefixes[prefix]; !ok {
				return true
			}
			if extension := filepath.Ext(key); extension != "" && mime.TypeByExtension(extension) != "" {
				return true
			}
			if _, ok := catalogKeys[key]; !ok {
				missing = append(missing, fmt.Sprintf("%s: %s", path, key))
			}
			return true
		})
	}
	assert.Empty(t, missing, "web catalog key literals missing from i18n.Catalog: %s", strings.Join(missing, ", "))
}

func makeCatalogKeySet() map[string]struct{} {
	keys := make(map[string]struct{}, len(i18n.Catalog))
	for _, entry := range i18n.Catalog {
		keys[entry.Key] = struct{}{}
	}
	return keys
}

func makeCatalogKeyPrefixSet() map[string]struct{} {
	prefixes := make(map[string]struct{})
	for _, entry := range i18n.Catalog {
		prefix, _, ok := strings.Cut(entry.Key, ".")
		if ok {
			prefixes[prefix] = struct{}{}
		}
	}
	return prefixes
}
