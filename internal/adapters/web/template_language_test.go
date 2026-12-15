package web

import (
	"io/fs"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/require"
)

func TestTemplatesHaveNoRussianTextOutsideTemplateActions(t *testing.T) {
	t.Parallel()
	err := fs.WalkDir(templateFiles, "templates", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		source, err := templateFiles.ReadFile(path)
		if err != nil {
			return err
		}
		outsideActions := strings.Builder{}
		inAction := false
		for index := 0; index < len(source); {
			if !inAction && strings.HasPrefix(string(source[index:]), "{{") {
				inAction = true
				index += 2
				continue
			}
			if inAction && strings.HasPrefix(string(source[index:]), "}}") {
				inAction = false
				index += 2
				continue
			}
			if !inAction {
				outsideActions.WriteByte(source[index])
			}
			index++
		}
		for _, r := range outsideActions.String() {
			require.False(t, unicode.Is(unicode.Cyrillic, r), "%s contains interface text outside a template action: %q", path, r)
		}
		return nil
	})
	require.NoError(t, err)
}
