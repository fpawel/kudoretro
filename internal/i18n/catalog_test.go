package i18n

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCatalogHasBothLanguagesAndNoUnusedKeys(t *testing.T) {
	t.Parallel()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	root := filepath.Clean(filepath.Join(filepath.Dir(file), ".."))
	var sources strings.Builder
	readFS := os.DirFS(root)
	require.NoError(t, fs.WalkDir(readFS, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || strings.HasSuffix(path, "_test.go") || path == "i18n/catalog.go" {
			return nil
		}
		if strings.HasSuffix(path, ".go") || strings.HasSuffix(path, ".html") || strings.HasSuffix(path, ".js") {
			data, readErr := fs.ReadFile(readFS, path)
			if readErr != nil {
				return readErr
			}
			sources.Write(data)
		}
		return nil
	}))
	used := sources.String()
	seen := map[string]bool{}
	var unused []string
	for _, entry := range Catalog {
		require.NotEmpty(t, entry.Key)
		require.NotEmpty(t, entry.Russian, entry.Key)
		require.NotEmpty(t, entry.English, entry.Key)
		require.False(t, seen[entry.Key], "duplicate catalog key %q", entry.Key)
		seen[entry.Key] = true
		if !strings.Contains(used, `"`+entry.Key+`"`) {
			unused = append(unused, entry.Key)
		}
	}
	require.Empty(t, unused, "unused catalog entries")
}

func TestTranslationCallsUseCatalogKeys(t *testing.T) {
	t.Parallel()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	root := os.DirFS(filepath.Join(filepath.Dir(file), ".."))
	templateCall := regexp.MustCompile(`\b(?:text|plural)\s+[^\s}]+\s+"([^"]+)"`)
	goCall := regexp.MustCompile(`\b(?:i18n\.(?:Text|Plural)|text|languagePlural)\(\s*[^,\n]+,\s*"([^"]+)"`)
	require.NoError(t, fs.WalkDir(root, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || strings.HasSuffix(path, "_test.go") {
			return err
		}
		var calls *regexp.Regexp
		switch filepath.Ext(path) {
		case ".go":
			calls = goCall
		case ".html":
			calls = templateCall
		default:
			return nil
		}
		data, err := fs.ReadFile(root, path)
		if err != nil {
			return err
		}
		for _, match := range calls.FindAllSubmatch(data, -1) {
			assert.Contains(t, catalogByKey, string(match[1]), "%s: %s", path, match[1])
		}
		return nil
	}))
	// Ключи, передаваемые в i18n через переменные в SMTP и названиях колонок.
	for _, key := range []string{
		"email.activation.subject", "email.activation.intro", "email.recovery.subject", "email.recovery.intro",
		"column.went_well", "column.improve", "column.kudos",
	} {
		assert.Contains(t, catalogByKey, key)
	}
}

func TestRussianPluralForms(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		count int
		want  string
	}{
		{0, "карточек"}, {1, "карточка"}, {2, "карточки"}, {5, "карточек"},
		{11, "карточек"}, {21, "карточка"}, {22, "карточки"},
	} {
		require.Equal(t, test.want, Plural("ru", "count.card", test.count), "count %d", test.count)
	}
	for _, test := range []struct {
		count int
		want  string
	}{{0, "cards"}, {1, "card"}, {2, "cards"}, {5, "cards"}, {11, "cards"}, {21, "cards"}, {22, "cards"}} {
		require.Equal(t, test.want, Plural("en", "count.card", test.count), "count %d", test.count)
	}
}

func TestTextReturnsUnknownKey(t *testing.T) {
	t.Parallel()
	for _, language := range []string{"ru", "en"} {
		require.NotPanics(t, func() { Text(language, "missing.key") }, language)
		require.Equal(t, "missing.key", Text(language, "missing.key"), language)
	}
}

func TestPluralReturnsUnknownKey(t *testing.T) {
	t.Parallel()
	for _, language := range []string{"ru", "en"} {
		for _, count := range []int{0, 1, 2, 5} {
			require.NotPanics(t, func() { Plural(language, "missing.plural", count) }, "%s %d", language, count)
			require.Equal(t, "missing.plural", Plural(language, "missing.plural", count), "%s %d", language, count)
		}
	}
}
