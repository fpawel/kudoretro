package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type textTestRepository struct {
	cardBody        string
	kudosText       string
	actionBody      string
	memberSummary   MemberSummary
	summaryTeamID   domain.ID
	summaryMemberID domain.ID
	reactionPhase   domain.RetroPhase
	reactionChange  bool
	reactionKey     string
}

type memberSummarySessionValidator struct {
	member Member
	err    error
}

func (v *memberSummarySessionValidator) ValidateMemberSession(context.Context, domain.ID, domain.ID) (Member, error) {
	return v.member, v.err
}

func (*textTestRepository) CreateRetrospective(context.Context, *domain.Retrospective, []domain.RetroColumn) error {
	return nil
}
func (*textTestRepository) HasUnfinishedRetrospective(context.Context, domain.ID) (bool, error) {
	return false, nil
}
func (*textTestRepository) DeleteRetrospective(context.Context, domain.ID, domain.ID) error {
	return nil
}
func (*textTestRepository) ListRetrospectives(context.Context, domain.ID) ([]RetrospectiveListItem, error) {
	return nil, nil
}
func (r *textTestRepository) MemberSummary(_ context.Context, teamID, memberID domain.ID) (MemberSummary, error) {
	r.summaryTeamID, r.summaryMemberID = teamID, memberID
	return r.memberSummary, nil
}
func (*textTestRepository) GetRetroBoard(context.Context, domain.ID, domain.ID) (domain.RetroBoard, error) {
	return domain.RetroBoard{}, nil
}
func (*textTestRepository) StartRetroTimer(context.Context, domain.ID, domain.ID, domain.ID, domain.RetroPhase, domain.ID, int64) error {
	return nil
}
func (*textTestRepository) PauseRetroTimer(context.Context, domain.ID, domain.ID, domain.ID, int64) error {
	return nil
}
func (*textTestRepository) ResumeRetroTimer(context.Context, domain.ID, domain.ID, domain.ID, int64) error {
	return nil
}
func (*textTestRepository) AddMinuteToRetroTimer(context.Context, domain.ID, domain.ID, domain.ID, int64) error {
	return nil
}
func (*textTestRepository) StopRetroTimer(context.Context, domain.ID, domain.ID, domain.ID) error {
	return nil
}
func (*textTestRepository) ReassignFacilitator(context.Context, domain.ID, domain.ID, domain.ID) (domain.ID, error) {
	return "", nil
}
func (*textTestRepository) EnsureTeamRetrospective(context.Context, domain.ID, domain.ID) error {
	return nil
}

func (r *textTestRepository) CreateCard(_ context.Context, _ domain.ID, _ string, card *domain.Card) error {
	r.cardBody = card.Body
	return nil
}
func (*textTestRepository) ListCardOwnerTags(context.Context, domain.ID, domain.ID) ([]domain.EntryOwnerTag, error) {
	return nil, nil
}
func (*textTestRepository) ListOwnedCards(context.Context, domain.ID, domain.ID, []domain.ID) ([]domain.Card, error) {
	return nil, nil
}
func (r *textTestRepository) UpdateOwnedCard(_ context.Context, _, _, _ domain.ID, _, body string) error {
	r.cardBody = body
	return nil
}
func (*textTestRepository) DeleteOwnedCard(context.Context, domain.ID, domain.ID, domain.ID, string, string) error {
	return nil
}
func (*textTestRepository) DeleteModeratedEntry(context.Context, domain.ID, domain.ID, domain.ID, ModeratedEntryKind) error {
	return nil
}
func (*textTestRepository) RevealCards(context.Context, domain.ID, domain.ID, func([]domain.ID) error) error {
	return nil
}

func (r *textTestRepository) CreateKudos(_ context.Context, _ domain.ID, _, _ string, kudos *domain.Kudos) error {
	r.kudosText = kudos.Message
	return nil
}
func (*textTestRepository) ListKudosOwnerTags(context.Context, domain.ID, domain.ID) ([]domain.EntryOwnerTag, error) {
	return nil, nil
}
func (*textTestRepository) ListOwnedKudos(context.Context, domain.ID, domain.ID, []domain.ID) ([]domain.Kudos, error) {
	return nil, nil
}
func (r *textTestRepository) UpdateOwnedKudos(_ context.Context, _, _, _ domain.ID, _ string, _ func(domain.ID) string, _, message string) error {
	r.kudosText = message
	return nil
}
func (*textTestRepository) DeleteOwnedKudos(context.Context, domain.ID, domain.ID, domain.ID, string, string, func(domain.ID) string) error {
	return nil
}
func (r *textTestRepository) ChangeKudosReaction(_ context.Context, _, _, _, _ domain.ID, _ KudosReactionKind, reactionKey string, _ bool) (bool, domain.RetroPhase, error) {
	r.reactionKey = reactionKey
	return r.reactionChange, r.reactionPhase, nil
}
func (*textTestRepository) ListOwnKudosReactions(context.Context, domain.ID, domain.ID, []KudosReactionLookup) ([]KudosReactionRow, error) {
	return nil, nil
}
func (*textTestRepository) ListKudosReactionTotals(context.Context, domain.ID, domain.ID, []domain.ID) ([]KudosReactionTotal, error) {
	return nil, nil
}
func (r *textTestRepository) CreateActionItem(_ context.Context, item *domain.ActionItem) error {
	r.actionBody = item.Body
	return nil
}
func (*textTestRepository) UpdateActionItem(context.Context, domain.ID, domain.ID, domain.ID, string, domain.ID) error {
	return nil
}
func (*textTestRepository) DeleteActionItem(context.Context, domain.ID, domain.ID, domain.ID) error {
	return nil
}
func (*textTestRepository) ListTeamActionItems(context.Context, domain.ID, string, domain.ID) ([]domain.ActionItem, error) {
	return nil, nil
}
func (*textTestRepository) GetTeamActionItem(context.Context, domain.ID, domain.ID) (domain.ActionItem, error) {
	return domain.ActionItem{}, nil
}
func (*textTestRepository) SetActionItemCompleted(context.Context, domain.ID, domain.ID, bool) error {
	return nil
}
func (*textTestRepository) FinishDiscussion(context.Context, domain.ID, domain.ID) error { return nil }
func (*textTestRepository) EnsureVotingMemberKey(context.Context, domain.ID, domain.ID, domain.ID, string) (bool, error) {
	return false, nil
}
func (*textTestRepository) VotingMemberKeyChanged(context.Context, domain.ID, domain.ID, domain.ID, string) (bool, error) {
	return false, nil
}
func (*textTestRepository) QuotaUsage(context.Context, domain.ID, string) (map[domain.ID]int, error) {
	return map[domain.ID]int{}, nil
}
func (*textTestRepository) CollectionProgress(context.Context, domain.ID) (CollectionProgress, error) {
	return CollectionProgress{}, nil
}
func (*textTestRepository) GroupEntries(context.Context, domain.ID, domain.ID, domain.ID, GroupingEntry, GroupingEntry) error {
	return nil
}
func (*textTestRepository) RemoveCardFromGroup(context.Context, domain.ID, domain.ID, domain.ID, domain.ID) error {
	return nil
}
func (*textTestRepository) UpdateGroupTitle(context.Context, domain.ID, domain.ID, domain.ID, string) error {
	return nil
}
func (*textTestRepository) StartVoting(context.Context, domain.ID, domain.ID, int) error { return nil }
func (*textTestRepository) ChangeVote(context.Context, domain.ID, domain.ID, domain.ID, string, string, VoteEntry, bool) error {
	return nil
}
func (*textTestRepository) SeedDemoVote(context.Context, domain.ID, domain.ID, domain.ID, string, VoteEntry, bool) error {
	return nil
}
func (*textTestRepository) SetVotingDone(context.Context, domain.ID, domain.ID, domain.ID, bool) error {
	return nil
}
func (*textTestRepository) FinishVoting(context.Context, domain.ID, domain.ID) error { return nil }
func (*textTestRepository) VotingStatus(context.Context, domain.ID, domain.ID, domain.ID, string, bool) (VotingStatus, error) {
	return VotingStatus{}, nil
}

type textTestEvents struct{}

func (textTestEvents) PublishBoardChanged(context.Context, domain.ID) {}

func TestRetroServiceMemberSummaryUsesOnlyValidatedSessionMember(t *testing.T) {
	t.Parallel()
	createdAt := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	repository := &textTestRepository{memberSummary: MemberSummary{
		TotalKudos:    1,
		ReceivedKudos: []MemberSummaryKudos{{RetroID: "retro", RetroTitle: "Sprint", RetroCreatedAt: createdAt, Count: 1, Messages: []string{"Thanks"}}},
	}}
	service := NewRetroService(repository, &memberSummarySessionValidator{member: Member{ID: "member", TeamID: "team"}}, textTestEvents{}, NewCreationRateLimiter(time.Now))
	summary, err := service.MemberSummary(context.Background(), "team", "member")
	require.NoError(t, err)
	assert.Equal(t, domain.ID("team"), repository.summaryTeamID)
	assert.Equal(t, domain.ID("member"), repository.summaryMemberID)
	assert.Equal(t, 1, summary.TotalKudos)
	assert.Equal(t, []string{"Thanks"}, summary.ReceivedKudos[0].Messages)

	deniedRepository := &textTestRepository{}
	deniedService := NewRetroService(deniedRepository, &memberSummarySessionValidator{err: ErrNotFound}, textTestEvents{}, NewCreationRateLimiter(time.Now))
	_, err = deniedService.MemberSummary(context.Background(), "team", "archived-member")
	require.ErrorIs(t, err, ErrNotFound)
	assert.Empty(t, deniedRepository.summaryTeamID, "summary repository is not called for an inactive session member")
}

func TestEntryTextIsNormalizedOnCreateAndUpdate(t *testing.T) {
	t.Parallel()
	const want = "первая строка\n\nвторая строка"
	input := " \r\nпервая строка  \r\n\r\n\r\nвторая строка \t\r\n "

	t.Run("card create", func(t *testing.T) {
		t.Parallel()
		repo := &textTestRepository{}
		service := NewRetroService(repo, TeamService{}, textTestEvents{}, NewCreationRateLimiter(time.Now))
		_, err := service.AddCard(context.Background(), PersonalKey{}, "member", "retro-card-create", "column", input)
		require.NoError(t, err, "AddCard")
		assert.Equal(t, want, repo.cardBody)
	})

	t.Run("card update", func(t *testing.T) {
		t.Parallel()
		repo := &textTestRepository{}
		service := NewRetroService(repo, TeamService{}, textTestEvents{}, NewCreationRateLimiter(time.Now))
		require.NoError(t, service.UpdateOwnedCard(context.Background(), PersonalKey{}, "member", "retro", "card", input), "UpdateOwnedCard")
		assert.Equal(t, want, repo.cardBody)
	})

	t.Run("kudos create", func(t *testing.T) {
		t.Parallel()
		repo := &textTestRepository{}
		service := NewRetroService(repo, TeamService{}, textTestEvents{}, NewCreationRateLimiter(time.Now))
		_, err := service.AddKudos(context.Background(), PersonalKey{}, "sender", "retro-kudos-create", "column", "recipient", input)
		require.NoError(t, err, "AddKudos")
		assert.Equal(t, want, repo.kudosText)
	})

	t.Run("kudos update", func(t *testing.T) {
		t.Parallel()
		repo := &textTestRepository{}
		service := NewRetroService(repo, TeamService{}, textTestEvents{}, NewCreationRateLimiter(time.Now))
		require.NoError(t, service.UpdateOwnedKudos(context.Background(), PersonalKey{}, "sender", "retro", "kudos", "recipient", input), "UpdateOwnedKudos")
		assert.Equal(t, want, repo.kudosText)
	})
}

func TestActionItemTextIsNormalizedAndLimited(t *testing.T) {
	t.Parallel()
	repository := &textTestRepository{}
	service := NewRetroService(repository, TeamService{}, textTestEvents{}, NewCreationRateLimiter(time.Now))
	item, err := service.AddActionItem(context.Background(), "team", "retro", "  first line  \r\n\r\n\r\nsecond line \t ", "")
	require.NoError(t, err)
	assert.Equal(t, "first line\n\nsecond line", item.Body)
	assert.Equal(t, item.Body, repository.actionBody)
	_, err = service.AddActionItem(context.Background(), "team", "retro", " \n ", "")
	require.ErrorIs(t, err, ErrInvalidActionItem)
	_, err = service.AddActionItem(context.Background(), "team", "retro", strings.Repeat("a", 501), "")
	assert.ErrorIs(t, err, ErrInvalidActionItem)
}

func TestPersonalKeyCheckUsesSeparateHMACDomain(t *testing.T) {
	t.Parallel()
	key := PersonalKey{1, 2, 3, 4, 5}
	assert.Equal(t, "[redacted]", key.String())
	assert.Equal(t, slog.StringValue("[redacted]"), key.LogValue())
	encoded, err := json.Marshal(key)
	require.NoError(t, err)
	assert.Equal(t, "[1,2,3,4,5,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]", string(encoded))
	check := personalKeyCheck(key, "retro", "member")
	assert.NotEqual(t, entryOwnerTag(key, "retro", "member", "entry"), check)
	assert.NotEqual(t, voteKey(key, "retro", "member"), check)
	assert.NotEqual(t, quotaOwnerKey(key, "retro", "member"), check)
	assert.NotEqual(t, kudosPairKey(key, "retro", "member", "recipient"), check)
	assert.NotEqual(t, personalKeyCheck(PersonalKey{5, 4, 3, 2, 1}, "retro", "member"), check)
	assert.NotEqual(t, personalKeyCheck(key, "other-retro", "member"), check)
	assert.NotEqual(t, personalKeyCheck(key, "retro", "other-member"), check)
}

type actionItemCompletionRepository struct {
	RetroRepository
	retros   []RetrospectiveListItem
	itemID   domain.ID
	teamID   domain.ID
	done     bool
	setCalls int
}

func (r *actionItemCompletionRepository) ListRetrospectives(context.Context, domain.ID) ([]RetrospectiveListItem, error) {
	return r.retros, nil
}

func (*actionItemCompletionRepository) GetTeamActionItem(context.Context, domain.ID, domain.ID) (domain.ActionItem, error) {
	return domain.ActionItem{RetroID: "source-results"}, nil
}

func (r *actionItemCompletionRepository) SetActionItemCompleted(_ context.Context, teamID, itemID domain.ID, done bool) error {
	r.teamID, r.itemID, r.done = teamID, itemID, done
	r.setCalls++
	return nil
}

type actionItemCompletionEvents struct{ retroIDs []domain.ID }

func (e *actionItemCompletionEvents) PublishBoardChanged(_ context.Context, retroID domain.ID) {
	e.retroIDs = append(e.retroIDs, retroID)
}

func TestSetActionItemCompletedRefreshesSourceAndUnfinishedTeamRetros(t *testing.T) {
	t.Parallel()
	repository := &actionItemCompletionRepository{retros: []RetrospectiveListItem{
		{Retro: domain.Retrospective{ID: "source-results", Phase: domain.PhaseResults}},
		{Retro: domain.Retrospective{ID: "discussion", Phase: domain.PhaseDiscussion}},
		{Retro: domain.Retrospective{ID: "other-results", Phase: domain.PhaseResults}},
	}}
	events := &actionItemCompletionEvents{}
	service := NewRetroService(repository, TeamService{}, events, NewCreationRateLimiter(time.Now))
	require.NoError(t, service.SetActionItemCompleted(context.Background(), "team", "item", true))
	assert.Equal(t, 1, repository.setCalls)
	assert.Equal(t, domain.ID("team"), repository.teamID)
	assert.Equal(t, domain.ID("item"), repository.itemID)
	assert.True(t, repository.done)
	assert.Equal(t, []domain.ID{"source-results", "discussion"}, events.retroIDs)
}

type reactionTestEvents struct{ published int }

func (e *reactionTestEvents) PublishBoardChanged(context.Context, domain.ID) { e.published++ }

func TestKudosReactionKeyIsPerMessageAndPublishesOnlyInDiscussion(t *testing.T) {
	t.Parallel()
	repository := &textTestRepository{reactionPhase: domain.PhaseVoting, reactionChange: true}
	events := &reactionTestEvents{}
	service := NewRetroService(repository, TeamService{}, events, NewCreationRateLimiter(time.Now))
	key := PersonalKey{1, 2, 3}
	phase, err := service.ChangeKudosReaction(context.Background(), key, "team", "retro", "member", "kudos-a", KudosReactionClap, true)
	require.NoError(t, err)
	assert.Equal(t, domain.PhaseVoting, phase)
	assert.Zero(t, events.published, "voting reactions must not publish board events")
	firstKey := repository.reactionKey
	assert.Equal(t, assignmentHMAC(key, "reaction|retro|member|kudos-a"), firstKey)

	repository.reactionPhase = domain.PhaseDiscussion
	phase, err = service.ChangeKudosReaction(context.Background(), key, "team", "retro", "member", "kudos-b", KudosReactionClap, true)
	require.NoError(t, err)
	assert.Equal(t, domain.PhaseDiscussion, phase)
	assert.Equal(t, 1, events.published)
	assert.NotEqual(t, firstKey, repository.reactionKey, "reaction keys must not link messages from one member")
	repository.reactionChange = false
	_, err = service.ChangeKudosReaction(context.Background(), key, "team", "retro", "member", "kudos-c", KudosReactionClap, true)
	require.NoError(t, err)
	assert.Equal(t, 1, events.published, "an idempotent change must not publish a discussion event")

	_, err = service.ChangeKudosReaction(context.Background(), key, "team", "retro", "member", "kudos-d", KudosReactionKind("thumbs-down"), true)
	assert.ErrorIs(t, err, ErrInvalidKudosReaction)
}

func TestEntryTextRejectsBlankAfterNormalization(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		call func(RetroService) error
	}{
		{name: "card create", call: func(s RetroService) error {
			_, err := s.AddCard(context.Background(), PersonalKey{}, "member", "retro", "column", " \r\n \t\n")
			return err
		}},
		{name: "card update", call: func(s RetroService) error {
			return s.UpdateOwnedCard(context.Background(), PersonalKey{}, "member", "retro", "card", " \r\n \t\n")
		}},
		{name: "kudos create", call: func(s RetroService) error {
			_, err := s.AddKudos(context.Background(), PersonalKey{}, "sender", "retro", "column", "recipient", " \r\n \t\n")
			return err
		}},
		{name: "kudos update", call: func(s RetroService) error {
			return s.UpdateOwnedKudos(context.Background(), PersonalKey{}, "sender", "retro", "kudos", "recipient", " \r\n \t\n")
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			service := NewRetroService(&textTestRepository{}, TeamService{}, textTestEvents{}, NewCreationRateLimiter(time.Now))
			require.ErrorIs(t, test.call(service), ErrEmptyText)
		})
	}
}
