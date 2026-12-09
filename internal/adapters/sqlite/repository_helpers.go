package sqlite

import (
	"fmt"
	"time"

	"github.com/fpawel/kudoretro/internal/app"
)

func requireAffectedRow(count int64, err error) error {
	if err != nil {
		return err
	}
	if count != 1 {
		return app.ErrNotFound
	}
	return nil
}

func formatTime(value time.Time) string {
	return value.UTC().Format(time.RFC3339Nano)
}

func parseTime(value string) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse stored time %q: %w", value, err)
	}
	return parsed, nil
}
