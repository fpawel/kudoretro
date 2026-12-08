package domain

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewIDReturnsUniqueNonEmptyIDs(t *testing.T) {
	seen := make(map[ID]struct{}, 100)
	for range 100 {
		id := NewID()
		if id == "" {
			require.FailNow(t, "NewID() returned an empty ID")
		}
		require.NotContains(t, seen, id)
		seen[id] = struct{}{}
	}
}
