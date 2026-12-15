package domain

import "testing"

func TestRetroColumnLocalizedTitle(t *testing.T) {
	t.Parallel()
	column := RetroColumn{TitleKey: "column.went_well"}
	if got := column.LocalizedTitle("ru"); got != "Что прошло хорошо?" {
		t.Fatalf("Russian title = %q", got)
	}
	if got := column.LocalizedTitle("en"); got != "What went well?" {
		t.Fatalf("English title = %q", got)
	}

	custom := RetroColumn{Title: "My custom column"}
	if got := custom.LocalizedTitle("ru"); got != custom.Title {
		t.Fatalf("custom title changed: %q", got)
	}
}
