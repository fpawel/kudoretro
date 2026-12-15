package web

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

var (
	hintTemplateCall = regexp.MustCompile(`\{\{\s*hintAttrs(?:\s+[^"\n]+)?\s+"([^"]+)"`)
)

func TestHintDictionaryMatchesAndRendersTemplateReferences(t *testing.T) {
	t.Parallel()
	used := make(map[string]bool)
	err := fs.WalkDir(templateFiles, "templates", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		source, err := templateFiles.ReadFile(path)
		if err != nil {
			return err
		}
		for _, match := range hintTemplateCall.FindAllSubmatch(source, -1) {
			used[string(match[1])] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for key := range controlHints {
		if !used[key] {
			t.Errorf("hint %q is not used by an HTML template", key)
		}
		templateSource := fmt.Sprintf(`{{hintAttrs "ru" %q}}`, key)
		parsedTemplate, parseErr := template.New("hint").Funcs(template.FuncMap{"hintAttrs": hintAttrsLanguage}).Parse(templateSource)
		if parseErr != nil {
			t.Fatalf("parse hint template %q: %v", key, parseErr)
		}
		var rendered bytes.Buffer
		if renderErr := parsedTemplate.Execute(&rendered, nil); renderErr != nil {
			t.Errorf("render hint %q: %v", key, renderErr)
		}
		if !strings.Contains(rendered.String(), `data-hint-title=`) || !strings.Contains(rendered.String(), `data-hint-text=`) {
			t.Errorf("hint %q rendered incomplete attributes: %s", key, rendered.String())
		}
	}
	for key := range used {
		if _, ok := controlHints[key]; !ok {
			t.Errorf("template references unknown hint %q", key)
		}
	}

	parsed, err := template.New("unknown").Funcs(template.FuncMap{"hintAttrs": hintAttrsLanguage}).Parse(`{{hintAttrs "ru" "missing-hint"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := parsed.Execute(&bytes.Buffer{}, nil); err == nil {
		t.Fatal("rendering an unknown hint should fail")
	}
}
