package domain

import "testing"

func TestNewIDReturnsUniqueNonEmptyIDs(t *testing.T) {
	seen := make(map[ID]struct{}, 100)
	for range 100 {
		id := NewID()
		if id == "" {
			t.Fatal("NewID() returned an empty ID")
		}
		if _, ok := seen[id]; ok {
			t.Fatalf("NewID() returned duplicate %q", id)
		}
		seen[id] = struct{}{}
	}
}
