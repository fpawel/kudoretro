package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type groupingTestRepository struct {
	RetroRepository
	groupErr       error
	groupCalls     int
	groupID        domain.ID
	source         GroupingEntry
	target         GroupingEntry
	removeThemeID  domain.ID
	removeCardID   domain.ID
	title          string
	titleThemeID   domain.ID
	removeErr      error
	titleUpdateErr error
}

func (r *groupingTestRepository) GroupEntries(_ context.Context, _, _, groupID domain.ID, source, target GroupingEntry) error {
	r.groupCalls++
	r.groupID, r.source, r.target = groupID, source, target
	return r.groupErr
}

func (r *groupingTestRepository) RemoveCardFromGroup(_ context.Context, _, _, themeID, cardID domain.ID) error {
	r.removeThemeID, r.removeCardID = themeID, cardID
	return r.removeErr
}

func (r *groupingTestRepository) UpdateGroupTitle(_ context.Context, _, _, themeID domain.ID, title string) error {
	r.titleThemeID, r.title = themeID, title
	return r.titleUpdateErr
}

type groupingTestEvents struct{ published int }

func (e *groupingTestEvents) PublishBoardChanged(context.Context, domain.ID) { e.published++ }

func TestRetroServiceGroupingTransitions(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		source GroupingEntry
		target GroupingEntry
	}{
		{
			name:   "separate cards create a group",
			source: GroupingEntry{Kind: GroupingCard, ID: "card-a"},
			target: GroupingEntry{Kind: GroupingCard, ID: "card-b"},
		},
		{
			name:   "card joins a group",
			source: GroupingEntry{Kind: GroupingCard, ID: "card-a"},
			target: GroupingEntry{Kind: GroupingTheme, ID: "group-a"},
		},
		{
			name:   "groups merge",
			source: GroupingEntry{Kind: GroupingTheme, ID: "group-a"},
			target: GroupingEntry{Kind: GroupingTheme, ID: "group-b"},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			repository := &groupingTestRepository{}
			events := &groupingTestEvents{}
			service := NewRetroService(repository, TeamService{}, events, "secret", NewCreationRateLimiter(time.Now))
			groupID, err := service.Group(context.Background(), "team", "retro", test.source, test.target)
			require.NoError(t, err)
			assert.Equal(t, test.source, repository.source)
			assert.Equal(t, test.target, repository.target)
			if test.target.Kind == GroupingTheme {
				assert.Equal(t, test.target.ID, groupID)
			} else {
				assert.NotEmpty(t, repository.groupID)
				assert.Equal(t, repository.groupID, groupID)
			}
			assert.Equal(t, 1, events.published)
		})
	}
}

func TestRetroServiceRejectsInvalidGroupingAndUnavailablePhase(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		source GroupingEntry
		target GroupingEntry
		err    error
	}{
		{
			name:   "kudos are not groupable",
			source: GroupingEntry{Kind: GroupingEntryKind("kudos"), ID: "kudos"},
			target: GroupingEntry{Kind: GroupingCard, ID: "card"},
			err:    ErrInvalidGrouping,
		},
		{
			name:   "same entry cannot be grouped with itself",
			source: GroupingEntry{Kind: GroupingCard, ID: "card"},
			target: GroupingEntry{Kind: GroupingCard, ID: "card"},
			err:    ErrInvalidGrouping,
		},
		{
			name:   "group cannot be dropped onto card",
			source: GroupingEntry{Kind: GroupingTheme, ID: "group"},
			target: GroupingEntry{Kind: GroupingCard, ID: "card"},
			err:    ErrInvalidGrouping,
		},
		{
			name:   "collect phase rejects grouping",
			source: GroupingEntry{Kind: GroupingCard, ID: "card-a"},
			target: GroupingEntry{Kind: GroupingCard, ID: "card-b"},
			err:    ErrGroupingUnavailable,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			repository := &groupingTestRepository{groupErr: test.err}
			events := &groupingTestEvents{}
			service := NewRetroService(repository, TeamService{}, events, "secret", NewCreationRateLimiter(time.Now))
			_, err := service.Group(context.Background(), "team", "retro", test.source, test.target)
			require.ErrorIs(t, err, test.err)
			if errors.Is(test.err, ErrInvalidGrouping) {
				assert.Zero(t, repository.groupCalls, "invalid entries should be rejected before persistence")
			} else {
				assert.Equal(t, 1, repository.groupCalls)
			}
			assert.Zero(t, events.published, "failed grouping should not publish a board event")
		})
	}
}

func TestRetroServiceGroupTitleAndCardRemoval(t *testing.T) {
	t.Parallel()
	repository := &groupingTestRepository{}
	events := &groupingTestEvents{}
	service := NewRetroService(repository, TeamService{}, events, "secret", NewCreationRateLimiter(time.Now))

	require.NoError(t, service.UpdateGroupTitle(context.Background(), "team", "retro", "group", "  Релиз  "))
	assert.Equal(t, "Релиз", repository.title)
	assert.Equal(t, domain.ID("group"), repository.titleThemeID)
	assert.Equal(t, 1, events.published)

	err := service.UpdateGroupTitle(context.Background(), "team", "retro", "group", strings.Repeat("я", 101))
	require.ErrorIs(t, err, ErrInvalidGroupTitle)
	assert.Equal(t, 1, events.published, "invalid title should not publish a board event")

	require.NoError(t, service.RemoveCardFromGroup(context.Background(), "team", "retro", "group", "card"))
	assert.Equal(t, domain.ID("group"), repository.removeThemeID)
	assert.Equal(t, domain.ID("card"), repository.removeCardID)
	assert.Equal(t, 2, events.published)
}
