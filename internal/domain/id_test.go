package domain

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewIDReturnsUniqueNonEmptyIDs(t *testing.T) {
	t.Parallel()
	seen := make(map[ID]struct{}, 100)
	for range 100 {
		id := NewID()
		require.NotEmpty(t, id, "NewID() returned an empty ID")
		require.NotContains(t, seen, id)
		seen[id] = struct{}{}
	}
}
