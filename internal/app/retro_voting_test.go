package app

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSuggestedVoteBudget(t *testing.T) {
	t.Parallel()
	cases := []struct{ items, want int }{{0, 1}, {1, 1}, {3, 1}, {4, 1}, {5, 2}, {9, 3}, {20, 5}, {100, 5}}
	for _, test := range cases {
		t.Run(strconv.Itoa(test.items), func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, test.want, SuggestedVoteBudget(test.items))
		})
	}
}
