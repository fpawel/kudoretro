package app

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"
	mathrand "math/rand"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fpawel/kudoretro/internal/domain"
)

type CollectionProgress struct {
	Contributors int
	Participants int
}

type GroupingEntryKind string

const (
	GroupingCard  GroupingEntryKind = "card"
	GroupingTheme GroupingEntryKind = "theme"
)

type GroupingEntry struct {
	Kind GroupingEntryKind
	ID   domain.ID
}

type VoteEntryKind string

const (
	VoteCard      VoteEntryKind = "card"
	VoteTheme     VoteEntryKind = "theme"
	VoteRecipient VoteEntryKind = "recipient"
)

type VoteEntry struct {
	Kind VoteEntryKind
	ID   domain.ID
}

type ModeratedEntryKind string

const (
	ModeratedCard  ModeratedEntryKind = "card"
	ModeratedKudos ModeratedEntryKind = "kudos"
)

type KudosReactionKind string

const (
	KudosReactionClap  KudosReactionKind = "clap"
	KudosReactionHeart KudosReactionKind = "heart"
	KudosReactionFire  KudosReactionKind = "fire"
	KudosReactionLaugh KudosReactionKind = "laugh"
)

type KudosReactionLookup struct {
	KudosID     domain.ID
	ReactionKey string
}

type KudosReactionRow struct {
	KudosID     domain.ID
	Kind        KudosReactionKind
	ReactionKey string
}

type KudosReactionTotal struct {
	KudosID domain.ID
	Kind    KudosReactionKind
	Count   int
}

type KudosReactionState struct {
	Own    map[domain.ID]map[KudosReactionKind]bool
	Totals map[domain.ID]map[KudosReactionKind]int
}

type VotingStatus struct {
	Budget         int
	UsedByColumn   map[domain.ID]int
	OwnVotes       map[VoteEntry]int
	OwnKudosVotes  map[domain.ID]bool
	KudosBudget    int
	KudosUsed      int
	Done           int
	Participants   int
	NotDoneMembers []Member
	IsDone         bool
}

type RetrospectiveListItem struct {
	Retro                    domain.Retrospective
	Facilitator              Member
	CardCount                int
	KudosCount               int
	VoteCount                int
	ActionItemCount          int
	CompletedActionItemCount int
}

type RetroRepository interface {
	CreateRetrospective(context.Context, *domain.Retrospective, []domain.RetroColumn) error
	HasUnfinishedRetrospective(context.Context, domain.ID) (bool, error)
	DeleteRetrospective(context.Context, domain.ID, domain.ID) error
	ListRetrospectives(context.Context, domain.ID) ([]RetrospectiveListItem, error)
	MemberSummary(context.Context, domain.ID, domain.ID) (MemberSummary, error)
	GetRetroBoard(context.Context, domain.ID, domain.ID) (domain.RetroBoard, error)
	StartRetroTimer(context.Context, domain.ID, domain.ID, domain.ID, domain.RetroPhase, domain.ID, int64) error
	PauseRetroTimer(context.Context, domain.ID, domain.ID, domain.ID, int64) error
	ResumeRetroTimer(context.Context, domain.ID, domain.ID, domain.ID, int64) error
	AddMinuteToRetroTimer(context.Context, domain.ID, domain.ID, domain.ID, int64) error
	StopRetroTimer(context.Context, domain.ID, domain.ID, domain.ID) error
	ReassignFacilitator(context.Context, domain.ID, domain.ID, domain.ID) (domain.ID, error)
	EnsureTeamRetrospective(context.Context, domain.ID, domain.ID) error
	CreateCard(context.Context, domain.ID, string, *domain.Card) error
	ListCardOwnerTags(context.Context, domain.ID, domain.ID) ([]domain.EntryOwnerTag, error)
	ListOwnedCards(context.Context, domain.ID, domain.ID, []domain.ID) ([]domain.Card, error)
	UpdateOwnedCard(context.Context, domain.ID, domain.ID, domain.ID, string, string) error
	DeleteOwnedCard(context.Context, domain.ID, domain.ID, domain.ID, string, string) error
	DeleteModeratedEntry(context.Context, domain.ID, domain.ID, domain.ID, ModeratedEntryKind) error
	RevealCards(context.Context, domain.ID, domain.ID, func([]domain.ID) error) error
	CreateKudos(context.Context, domain.ID, string, string, *domain.Kudos) error
	ListKudosOwnerTags(context.Context, domain.ID, domain.ID) ([]domain.EntryOwnerTag, error)
	ListOwnedKudos(context.Context, domain.ID, domain.ID, []domain.ID) ([]domain.Kudos, error)
	UpdateOwnedKudos(context.Context, domain.ID, domain.ID, domain.ID, string, func(domain.ID) string, string, string) error
	DeleteOwnedKudos(context.Context, domain.ID, domain.ID, domain.ID, string, string, func(domain.ID) string) error
	ChangeKudosReaction(context.Context, domain.ID, domain.ID, domain.ID, domain.ID, KudosReactionKind, string, bool) (bool, domain.RetroPhase, error)
	ListOwnKudosReactions(context.Context, domain.ID, domain.ID, []KudosReactionLookup) ([]KudosReactionRow, error)
	ListKudosReactionTotals(context.Context, domain.ID, domain.ID, []domain.ID) ([]KudosReactionTotal, error)
	CreateActionItem(context.Context, *domain.ActionItem) error
	UpdateActionItem(context.Context, domain.ID, domain.ID, domain.ID, string, domain.ID) error
	DeleteActionItem(context.Context, domain.ID, domain.ID, domain.ID) error
	ListTeamActionItems(context.Context, domain.ID, string, domain.ID) ([]domain.ActionItem, error)
	GetTeamActionItem(context.Context, domain.ID, domain.ID) (domain.ActionItem, error)
	SetActionItemCompleted(context.Context, domain.ID, domain.ID, bool) error
	FinishDiscussion(context.Context, domain.ID, domain.ID) error
	EnsureVotingMemberKey(context.Context, domain.ID, domain.ID, domain.ID, string) (bool, error)
	VotingMemberKeyChanged(context.Context, domain.ID, domain.ID, domain.ID, string) (bool, error)
	QuotaUsage(context.Context, domain.ID, string) (map[domain.ID]int, error)
	CollectionProgress(context.Context, domain.ID) (CollectionProgress, error)
	GroupEntries(context.Context, domain.ID, domain.ID, domain.ID, GroupingEntry, GroupingEntry) error
	RemoveCardFromGroup(context.Context, domain.ID, domain.ID, domain.ID, domain.ID) error
	UpdateGroupTitle(context.Context, domain.ID, domain.ID, domain.ID, string) error
	StartVoting(context.Context, domain.ID, domain.ID, int) error
	ChangeVote(context.Context, domain.ID, domain.ID, domain.ID, string, string, VoteEntry, bool) error
	// SeedDemoVote используется только внутренней seed-командой для демо-голосов.
	SeedDemoVote(context.Context, domain.ID, domain.ID, domain.ID, string, VoteEntry, bool) error
	SetVotingDone(context.Context, domain.ID, domain.ID, domain.ID, bool) error
	FinishVoting(context.Context, domain.ID, domain.ID) error
	VotingStatus(context.Context, domain.ID, domain.ID, domain.ID, string, bool) (VotingStatus, error)
}

type MemberSummaryKudos struct {
	RetroID        domain.ID
	RetroTitle     string
	RetroCreatedAt time.Time
	Count          int
	Messages       []string
}

type MemberSummaryActionItem struct {
	Body           string
	Completed      bool
	RetroID        domain.ID
	RetroTitle     string
	RetroCreatedAt time.Time
}

type MemberSummary struct {
	ReceivedKudos []MemberSummaryKudos
	TotalKudos    int
	ActionItems   []MemberSummaryActionItem
}

type BoardEventPublisher interface {
	PublishBoardChanged(context.Context, domain.ID)
}

type memberSessionValidator interface {
	ValidateMemberSession(context.Context, domain.ID, domain.ID) (Member, error)
}

type RetroService struct {
	repository RetroRepository
	teams      memberSessionValidator
	publish    func(context.Context, domain.ID)
	rateLimit  EntryCreationLimiter
}

func NewRetroService(repository RetroRepository, teams memberSessionValidator, events BoardEventPublisher, rateLimit EntryCreationLimiter) RetroService {
	return RetroService{repository: repository, teams: teams, publish: events.PublishBoardChanged, rateLimit: rateLimit}
}

func (s RetroService) Create(ctx context.Context, teamID domain.ID, title string, facilitatorID domain.ID) (domain.Retrospective, error) {
	return s.create(ctx, teamID, title, facilitatorID, nil)
}

func (s RetroService) CreateWithColumns(ctx context.Context, teamID domain.ID, title string, facilitatorID domain.ID, sourceColumns []domain.RetroColumn) (domain.Retrospective, error) {
	return s.create(ctx, teamID, title, facilitatorID, sourceColumns)
}

func (s RetroService) create(ctx context.Context, teamID domain.ID, title string, facilitatorID domain.ID, sourceColumns []domain.RetroColumn) (domain.Retrospective, error) {
	title = strings.TrimSpace(title)
	if title == "" || utf8.RuneCountInString(title) > 160 {
		return domain.Retrospective{}, fmt.Errorf("%w: %w", ErrInvalidRetro, ErrInvalidRetroTitle)
	}
	if _, err := s.teams.ValidateMemberSession(ctx, teamID, facilitatorID); err != nil {
		return domain.Retrospective{}, fmt.Errorf("%w: %w", ErrInvalidRetro, ErrFacilitatorUnavailable)
	}
	unfinished, err := s.repository.HasUnfinishedRetrospective(ctx, teamID)
	if err != nil {
		return domain.Retrospective{}, fmt.Errorf("check unfinished retrospective: %w", err)
	}
	if unfinished {
		return domain.Retrospective{}, ErrUnfinishedRetro
	}
	now := time.Now().UTC()
	retro := domain.Retrospective{ID: domain.NewID(), TeamID: teamID, Title: title, Phase: domain.PhaseCollect, FacilitatorMemberID: facilitatorID, CreatedAt: now}
	columns := sourceColumns
	if len(columns) == 0 {
		columns = []domain.RetroColumn{
			{TitleKey: "column.went_well", Kind: domain.ColumnRegular, Position: 0},
			{TitleKey: "column.improve", Kind: domain.ColumnRegular, Position: 1},
			{TitleKey: "column.kudos", Kind: domain.ColumnKudos, Position: 2},
		}
	}
	for index := range columns {
		columns[index].ID = domain.NewID()
	}
	if err := s.repository.CreateRetrospective(ctx, &retro, columns); err != nil {
		return domain.Retrospective{}, fmt.Errorf("create retrospective: %w", err)
	}
	return retro, nil
}

func (s RetroService) Delete(ctx context.Context, teamID, retroID domain.ID) error {
	return s.repository.DeleteRetrospective(ctx, teamID, retroID)
}

func (s RetroService) List(ctx context.Context, teamID domain.ID) ([]RetrospectiveListItem, error) {
	return s.repository.ListRetrospectives(ctx, teamID)
}

func (s RetroService) Board(ctx context.Context, teamID, retroID domain.ID) (domain.RetroBoard, error) {
	return s.repository.GetRetroBoard(ctx, teamID, retroID)
}

func (s RetroService) StartTimer(ctx context.Context, teamID, retroID, memberID, themeID domain.ID, duration time.Duration) error {
	if duration != 3*time.Minute && duration != 5*time.Minute && duration != 10*time.Minute {
		return ErrInvalidTimerDuration
	}
	board, err := s.timerBoardForFacilitator(ctx, teamID, retroID, memberID)
	if err != nil {
		return err
	}
	phase := board.Retro.Phase
	if phase != domain.PhaseCollect && phase != domain.PhaseDiscussion {
		return ErrTimerUnavailable
	}
	if phase == domain.PhaseCollect {
		themeID = ""
	} else if !retroBoardHasTheme(&board, themeID) {
		return ErrTimerUnavailable
	}
	endAt := time.Now().UTC().Add(duration).UnixMilli()
	if err := s.repository.StartRetroTimer(ctx, teamID, retroID, memberID, phase, themeID, endAt); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) PauseTimer(ctx context.Context, teamID, retroID, memberID domain.ID) error {
	if err := s.timerBoardForActiveFacilitator(ctx, teamID, retroID, memberID); err != nil {
		return err
	}
	if err := s.repository.PauseRetroTimer(ctx, teamID, retroID, memberID, time.Now().UTC().UnixMilli()); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) ResumeTimer(ctx context.Context, teamID, retroID, memberID domain.ID) error {
	if err := s.timerBoardForActiveFacilitator(ctx, teamID, retroID, memberID); err != nil {
		return err
	}
	if err := s.repository.ResumeRetroTimer(ctx, teamID, retroID, memberID, time.Now().UTC().UnixMilli()); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) AddTimerMinute(ctx context.Context, teamID, retroID, memberID domain.ID) error {
	if err := s.timerBoardForActiveFacilitator(ctx, teamID, retroID, memberID); err != nil {
		return err
	}
	if err := s.repository.AddMinuteToRetroTimer(ctx, teamID, retroID, memberID, time.Now().UTC().UnixMilli()); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) StopTimer(ctx context.Context, teamID, retroID, memberID domain.ID) error {
	if err := s.timerBoardForActiveFacilitator(ctx, teamID, retroID, memberID); err != nil {
		return err
	}
	if err := s.repository.StopRetroTimer(ctx, teamID, retroID, memberID); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) timerBoardForFacilitator(ctx context.Context, teamID, retroID, memberID domain.ID) (domain.RetroBoard, error) {
	board, err := s.repository.GetRetroBoard(ctx, teamID, retroID)
	if err != nil {
		return domain.RetroBoard{}, err
	}
	if board.Retro.FacilitatorMemberID != memberID {
		return domain.RetroBoard{}, ErrTimerForbidden
	}
	return board, nil
}

func (s RetroService) timerBoardForActiveFacilitator(ctx context.Context, teamID, retroID, memberID domain.ID) error {
	board, err := s.timerBoardForFacilitator(ctx, teamID, retroID, memberID)
	if err != nil {
		return err
	}
	if board.Retro.Phase != domain.PhaseCollect && board.Retro.Phase != domain.PhaseDiscussion {
		return ErrTimerUnavailable
	}
	if board.Retro.Timer.Phase != board.Retro.Phase || !board.Retro.Timer.Active() {
		return ErrTimerUnavailable
	}
	return nil
}

func retroBoardHasTheme(board *domain.RetroBoard, themeID domain.ID) bool {
	for _, theme := range board.Themes {
		if theme.ID == themeID {
			return true
		}
	}
	return false
}

func (s RetroService) MemberSummary(ctx context.Context, teamID, memberID domain.ID) (MemberSummary, error) {
	if _, err := s.teams.ValidateMemberSession(ctx, teamID, memberID); err != nil {
		return MemberSummary{}, err
	}
	return s.repository.MemberSummary(ctx, teamID, memberID)
}

func (s RetroService) ReassignFacilitator(ctx context.Context, teamID, retroID, newFacilitatorID domain.ID) (domain.ID, bool, error) {
	previousFacilitatorID, err := s.repository.ReassignFacilitator(ctx, teamID, retroID, newFacilitatorID)
	if err != nil {
		return "", false, err
	}
	changed := previousFacilitatorID != newFacilitatorID
	if changed {
		s.publish(ctx, retroID)
	}
	return previousFacilitatorID, changed, nil
}

func (s RetroService) AddActionItem(ctx context.Context, teamID, retroID domain.ID, body string, responsibleMemberID domain.ID) (domain.ActionItem, error) {
	body = normalizeEntryText(body)
	if body == "" || utf8.RuneCountInString(body) > 500 {
		return domain.ActionItem{}, ErrInvalidActionItem
	}
	item := domain.ActionItem{
		ID: domain.NewID(), TeamID: teamID, RetroID: retroID, Body: body,
		ResponsibleMemberID: responsibleMemberID, CreatedAt: time.Now().UTC(),
	}
	if err := s.repository.CreateActionItem(ctx, &item); err != nil {
		return domain.ActionItem{}, err
	}
	s.publish(ctx, retroID)
	return item, nil
}

func (s RetroService) UpdateActionItem(ctx context.Context, teamID, retroID, itemID domain.ID, body string, responsibleMemberID domain.ID) error {
	body = normalizeEntryText(body)
	if body == "" || utf8.RuneCountInString(body) > 500 {
		return ErrInvalidActionItem
	}
	if err := s.repository.UpdateActionItem(ctx, teamID, retroID, itemID, body, responsibleMemberID); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) DeleteActionItem(ctx context.Context, teamID, retroID, itemID domain.ID) error {
	if err := s.repository.DeleteActionItem(ctx, teamID, retroID, itemID); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) ListTeamActionItems(ctx context.Context, teamID domain.ID, status string, excludeRetroID domain.ID) ([]domain.ActionItem, error) {
	return s.repository.ListTeamActionItems(ctx, teamID, status, excludeRetroID)
}

func (s RetroService) TeamActionItem(ctx context.Context, teamID, itemID domain.ID) (domain.ActionItem, error) {
	return s.repository.GetTeamActionItem(ctx, teamID, itemID)
}

func (s RetroService) SetActionItemCompleted(ctx context.Context, teamID, itemID domain.ID, completed bool) error {
	item, err := s.repository.GetTeamActionItem(ctx, teamID, itemID)
	if err != nil {
		return err
	}
	retros, err := s.repository.ListRetrospectives(ctx, teamID)
	if err != nil {
		return fmt.Errorf("list team retrospectives before action item completion change: %w", err)
	}
	if err := s.repository.SetActionItemCompleted(ctx, teamID, itemID, completed); err != nil {
		return err
	}
	s.publish(ctx, item.RetroID)
	for i := range retros {
		retro := &retros[i].Retro
		if retro.ID != item.RetroID && retro.Phase != domain.PhaseResults {
			s.publish(ctx, retro.ID)
		}
	}
	return nil
}

func (s RetroService) FinishDiscussion(ctx context.Context, teamID, retroID domain.ID) error {
	if err := s.repository.FinishDiscussion(ctx, teamID, retroID); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) AuthorizeTeam(ctx context.Context, teamID, retroID domain.ID) error {
	return s.repository.EnsureTeamRetrospective(ctx, teamID, retroID)
}

func (s RetroService) AddCard(ctx context.Context, key PersonalKey, memberID, retroID, columnID domain.ID, body string) (domain.Card, error) {
	body = normalizeEntryText(body)
	if body == "" {
		return domain.Card{}, ErrEmptyText
	}
	if utf8.RuneCountInString(body) > 2000 {
		return domain.Card{}, ErrInvalidCard
	}
	commitRate, err := s.rateLimit.Reserve(retroID, memberID)
	if err != nil {
		return domain.Card{}, err
	}
	committed := false
	defer func() {
		if !committed {
			commitRate(false)
		}
	}()
	card := domain.Card{ID: domain.NewID(), RetroID: retroID, ColumnID: columnID, Body: body}
	card.OwnerTag = entryOwnerTag(key, retroID, memberID, card.ID)
	if err := s.repository.CreateCard(ctx, memberID, quotaOwnerKey(key, retroID, memberID), &card); err != nil {
		return domain.Card{}, fmt.Errorf("create card: %w", err)
	}
	commitRate(true)
	committed = true
	s.publish(ctx, retroID)
	card.OwnerTag = ""
	return card, nil
}

func (s RetroService) OwnCards(ctx context.Context, key PersonalKey, teamID, retroID, memberID domain.ID) ([]domain.Card, error) {
	tags, err := s.repository.ListCardOwnerTags(ctx, teamID, retroID)
	if err != nil {
		return nil, err
	}
	ids := matchingOwnerIDs(tags, retroID, memberID, func(r, m, id domain.ID) string { return entryOwnerTag(key, r, m, id) })
	return s.repository.ListOwnedCards(ctx, teamID, retroID, ids)
}

func (s RetroService) UpdateOwnedCard(ctx context.Context, key PersonalKey, memberID, retroID, cardID domain.ID, body string) error {
	body = normalizeEntryText(body)
	if body == "" {
		return ErrEmptyText
	}
	if utf8.RuneCountInString(body) > 2000 {
		return ErrInvalidCard
	}
	if err := s.repository.UpdateOwnedCard(ctx, memberID, retroID, cardID, entryOwnerTag(key, retroID, memberID, cardID), body); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) DeleteOwnedCard(ctx context.Context, key PersonalKey, memberID, retroID, cardID domain.ID) error {
	if err := s.repository.DeleteOwnedCard(ctx, memberID, retroID, cardID, quotaOwnerKey(key, retroID, memberID), entryOwnerTag(key, retroID, memberID, cardID)); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) DeleteModeratedEntry(ctx context.Context, teamID, retroID, entryID domain.ID, kind ModeratedEntryKind) error {
	if kind != ModeratedCard && kind != ModeratedKudos {
		return ErrInvalidModeratedEntry
	}
	if err := s.repository.DeleteModeratedEntry(ctx, teamID, retroID, entryID, kind); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) AddKudos(ctx context.Context, key PersonalKey, memberID, retroID, columnID, recipientID domain.ID, message string) (domain.Kudos, error) {
	message = normalizeEntryText(message)
	if message == "" {
		return domain.Kudos{}, ErrEmptyText
	}
	if utf8.RuneCountInString(message) > 500 || memberID == recipientID {
		return domain.Kudos{}, ErrInvalidKudos
	}
	commitRate, err := s.rateLimit.Reserve(retroID, memberID)
	if err != nil {
		return domain.Kudos{}, err
	}
	committed := false
	defer func() {
		if !committed {
			commitRate(false)
		}
	}()
	kudos := domain.Kudos{ID: domain.NewID(), RetroID: retroID, ColumnID: columnID, RecipientMemberID: recipientID, Message: message}
	kudos.OwnerTag = entryOwnerTag(key, retroID, memberID, kudos.ID)
	if err := s.repository.CreateKudos(ctx, memberID, quotaOwnerKey(key, retroID, memberID), kudosPairKey(key, retroID, memberID, recipientID), &kudos); err != nil {
		return domain.Kudos{}, fmt.Errorf("create kudos: %w", err)
	}
	commitRate(true)
	committed = true
	s.publish(ctx, retroID)
	kudos.OwnerTag = ""
	return kudos, nil
}

func (s RetroService) OwnKudos(ctx context.Context, key PersonalKey, teamID, retroID, memberID domain.ID) ([]domain.Kudos, error) {
	tags, err := s.repository.ListKudosOwnerTags(ctx, teamID, retroID)
	if err != nil {
		return nil, err
	}
	ids := matchingOwnerIDs(tags, retroID, memberID, func(r, m, id domain.ID) string { return entryOwnerTag(key, r, m, id) })
	return s.repository.ListOwnedKudos(ctx, teamID, retroID, ids)
}

func (s RetroService) UpdateOwnedKudos(ctx context.Context, key PersonalKey, memberID, retroID, kudosID, recipientID domain.ID, message string) error {
	message = normalizeEntryText(message)
	if message == "" {
		return ErrEmptyText
	}
	if utf8.RuneCountInString(message) > 500 || memberID == recipientID {
		return ErrInvalidKudos
	}
	keyForRecipient := func(id domain.ID) string { return kudosPairKey(key, retroID, memberID, id) }
	if err := s.repository.UpdateOwnedKudos(ctx, memberID, retroID, kudosID, entryOwnerTag(key, retroID, memberID, kudosID), keyForRecipient, string(recipientID), message); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func normalizeEntryText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	cleaned := make([]string, 0, len(lines))
	previousBlank := false
	for _, line := range lines {
		line = strings.TrimRightFunc(line, unicode.IsSpace)
		blank := strings.TrimSpace(line) == ""
		if blank {
			if previousBlank {
				continue
			}
			line = ""
		}
		cleaned = append(cleaned, line)
		previousBlank = blank
	}
	return strings.TrimSpace(strings.Join(cleaned, "\n"))
}

func (s RetroService) DeleteOwnedKudos(ctx context.Context, key PersonalKey, memberID, retroID, kudosID domain.ID) error {
	keyForRecipient := func(id domain.ID) string { return kudosPairKey(key, retroID, memberID, id) }
	if err := s.repository.DeleteOwnedKudos(ctx, memberID, retroID, kudosID, quotaOwnerKey(key, retroID, memberID), entryOwnerTag(key, retroID, memberID, kudosID), keyForRecipient); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) Reveal(ctx context.Context, teamID, retroID domain.ID) error {
	return s.reveal(ctx, teamID, retroID, shuffleIDs)
}

func (s RetroService) RevealWithSeed(ctx context.Context, teamID, retroID domain.ID, seed int64, stableOrder map[domain.ID]string) error {
	random := mathrand.New(mathrand.NewSource(seed)) //nolint:gosec // Фиксированный seed нужен для воспроизводимого демо, не для секретов.
	return s.reveal(ctx, teamID, retroID, func(ids []domain.ID) error {
		sort.SliceStable(ids, func(left, right int) bool {
			return stableOrder[ids[left]] < stableOrder[ids[right]]
		})
		random.Shuffle(len(ids), func(left, right int) { ids[left], ids[right] = ids[right], ids[left] })
		return nil
	})
}

func (s RetroService) reveal(ctx context.Context, teamID, retroID domain.ID, shuffle func([]domain.ID) error) error {
	if err := s.repository.RevealCards(ctx, teamID, retroID, shuffle); err != nil {
		return fmt.Errorf("reveal retrospective cards: %w", err)
	}
	s.rateLimit.ClearRetro(retroID)
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) QuotaUsage(ctx context.Context, key PersonalKey, retroID, memberID domain.ID) (map[domain.ID]int, error) {
	return s.repository.QuotaUsage(ctx, retroID, quotaOwnerKey(key, retroID, memberID))
}

func (s RetroService) CollectionProgress(ctx context.Context, retroID domain.ID) (CollectionProgress, error) {
	return s.repository.CollectionProgress(ctx, retroID)
}

func (s RetroService) Group(ctx context.Context, teamID, retroID domain.ID, source, target GroupingEntry) error {
	if !validGroupingEntry(source) || !validGroupingEntry(target) || source == target || (source.Kind == GroupingTheme && target.Kind == GroupingCard) {
		return ErrInvalidGrouping
	}
	groupID := domain.NewID()
	if err := s.repository.GroupEntries(ctx, teamID, retroID, groupID, source, target); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) RemoveCardFromGroup(ctx context.Context, teamID, retroID, themeID, cardID domain.ID) error {
	if themeID == "" || cardID == "" {
		return ErrInvalidGrouping
	}
	if err := s.repository.RemoveCardFromGroup(ctx, teamID, retroID, themeID, cardID); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) UpdateGroupTitle(ctx context.Context, teamID, retroID, themeID domain.ID, title string) error {
	title = strings.TrimSpace(title)
	if utf8.RuneCountInString(title) > 100 {
		return ErrInvalidGroupTitle
	}
	if err := s.repository.UpdateGroupTitle(ctx, teamID, retroID, themeID, title); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) StartVoting(ctx context.Context, teamID, retroID domain.ID, budget int) error {
	if budget < 1 || budget > 10 {
		return ErrInvalidVoteBudget
	}
	if err := s.repository.StartVoting(ctx, teamID, retroID, budget); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) Vote(ctx context.Context, key PersonalKey, teamID, retroID, memberID domain.ID, entry VoteEntry, add bool) error {
	if (entry.Kind != VoteCard && entry.Kind != VoteTheme && entry.Kind != VoteRecipient) || entry.ID == "" {
		return ErrInvalidVote
	}
	if err := s.repository.ChangeVote(ctx, teamID, retroID, memberID, voteKey(key, retroID, memberID), personalKeyCheck(key, retroID, memberID), entry, add); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) ChangeKudosReaction(ctx context.Context, key PersonalKey, teamID, retroID, memberID, kudosID domain.ID, kind KudosReactionKind, add bool) (domain.RetroPhase, error) {
	if !validKudosReactionKind(kind) || kudosID == "" {
		return "", ErrInvalidKudosReaction
	}
	keyForMessage := kudosReactionKey(key, retroID, memberID, kudosID)
	changed, phase, err := s.repository.ChangeKudosReaction(ctx, teamID, retroID, memberID, kudosID, kind, keyForMessage, add)
	if err != nil {
		return "", err
	}
	if changed && phase == domain.PhaseDiscussion {
		s.publish(ctx, retroID)
	}
	return phase, nil
}

func (s RetroService) KudosReactionState(ctx context.Context, key PersonalKey, teamID, retroID, memberID domain.ID, kudosIDs []domain.ID, includeTotals bool) (KudosReactionState, error) {
	state := KudosReactionState{
		Own:    make(map[domain.ID]map[KudosReactionKind]bool),
		Totals: make(map[domain.ID]map[KudosReactionKind]int),
	}
	if len(kudosIDs) == 0 {
		return state, nil
	}
	lookups := make([]KudosReactionLookup, 0, len(kudosIDs))
	keysByKudos := make(map[domain.ID]string, len(kudosIDs))
	for _, kudosID := range kudosIDs {
		if _, ok := keysByKudos[kudosID]; ok {
			continue
		}
		reactionKey := kudosReactionKey(key, retroID, memberID, kudosID)
		keysByKudos[kudosID] = reactionKey
		lookups = append(lookups, KudosReactionLookup{KudosID: kudosID, ReactionKey: reactionKey})
	}
	if memberID != "" {
		rows, err := s.repository.ListOwnKudosReactions(ctx, teamID, retroID, lookups)
		if err != nil {
			return KudosReactionState{}, fmt.Errorf("list own kudos reactions: %w", err)
		}
		for _, row := range rows {
			if row.ReactionKey != keysByKudos[row.KudosID] {
				continue
			}
			if state.Own[row.KudosID] == nil {
				state.Own[row.KudosID] = make(map[KudosReactionKind]bool)
			}
			state.Own[row.KudosID][row.Kind] = true
		}
	}
	if includeTotals {
		totals, err := s.repository.ListKudosReactionTotals(ctx, teamID, retroID, kudosIDs)
		if err != nil {
			return KudosReactionState{}, fmt.Errorf("list kudos reaction totals: %w", err)
		}
		for _, total := range totals {
			if state.Totals[total.KudosID] == nil {
				state.Totals[total.KudosID] = make(map[KudosReactionKind]int)
			}
			state.Totals[total.KudosID][total.Kind] = total.Count
		}
	}
	return state, nil
}

// SeedDemoVote предназначен только для создания голосов демо-ретро и не должен вызываться из пользовательских сценариев.
func (s RetroService) SeedDemoVote(ctx context.Context, teamID, retroID, memberID domain.ID, entry VoteEntry, add bool) error {
	if (entry.Kind != VoteCard && entry.Kind != VoteTheme && entry.Kind != VoteRecipient) || entry.ID == "" {
		return ErrInvalidVote
	}
	return s.repository.SeedDemoVote(ctx, teamID, retroID, memberID, voteKey(PersonalKey{}, retroID, memberID), entry, add)
}

func (s RetroService) EnsureVotingMemberKey(ctx context.Context, key PersonalKey, teamID, retroID, memberID domain.ID) (bool, error) {
	return s.repository.EnsureVotingMemberKey(ctx, teamID, retroID, memberID, personalKeyCheck(key, retroID, memberID))
}

func (s RetroService) VotingMemberKeyChanged(ctx context.Context, key PersonalKey, teamID, retroID, memberID domain.ID) (bool, error) {
	return s.repository.VotingMemberKeyChanged(ctx, teamID, retroID, memberID, personalKeyCheck(key, retroID, memberID))
}

func (s RetroService) SetVotingDone(ctx context.Context, teamID, retroID, memberID domain.ID, done bool) error {
	if err := s.repository.SetVotingDone(ctx, teamID, retroID, memberID, done); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) FinishVoting(ctx context.Context, teamID, retroID domain.ID) error {
	if err := s.repository.FinishVoting(ctx, teamID, retroID); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) VotingStatus(ctx context.Context, key PersonalKey, teamID, retroID, memberID domain.ID, isParticipant, includeNames bool) (VotingStatus, error) {
	keyString := ""
	if isParticipant {
		keyString = voteKey(key, retroID, memberID)
	}
	return s.repository.VotingStatus(ctx, teamID, retroID, memberID, keyString, includeNames)
}

func validGroupingEntry(entry GroupingEntry) bool {
	return entry.ID != "" && (entry.Kind == GroupingCard || entry.Kind == GroupingTheme)
}

func quotaOwnerKey(key PersonalKey, retroID, memberID domain.ID) string {
	return assignmentHMAC(key, "quota|"+string(retroID)+"|"+string(memberID))
}

// entryOwnerTag связывает одну запись с участником через HMAC.
func entryOwnerTag(key PersonalKey, retroID, memberID, entryID domain.ID) string {
	return assignmentHMAC(key, "owner-tag|"+string(retroID)+"|"+string(memberID)+"|"+string(entryID))
}

func kudosPairKey(key PersonalKey, retroID, senderID, recipientID domain.ID) string {
	return assignmentHMAC(key, "kudos-pair|"+string(retroID)+"|"+string(senderID)+"|"+string(recipientID))
}

func voteKey(key PersonalKey, retroID, memberID domain.ID) string {
	return assignmentHMAC(key, "vote|"+string(retroID)+"|"+string(memberID))
}

func validKudosReactionKind(kind KudosReactionKind) bool {
	switch kind {
	case KudosReactionClap, KudosReactionHeart, KudosReactionFire, KudosReactionLaugh:
		return true
	default:
		return false
	}
}

func kudosReactionKey(key PersonalKey, retroID, memberID, kudosID domain.ID) string {
	return assignmentHMAC(key, "reaction|"+string(retroID)+"|"+string(memberID)+"|"+string(kudosID))
}

func personalKeyCheck(key PersonalKey, retroID, memberID domain.ID) string {
	return assignmentHMAC(key, "key-check|"+string(retroID)+"|"+string(memberID))
}

func assignmentHMAC(key PersonalKey, value string) string {
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

func matchingOwnerIDs(entries []domain.EntryOwnerTag, retroID, memberID domain.ID, ownerTag func(domain.ID, domain.ID, domain.ID) string) []domain.ID {
	var ids []domain.ID
	for _, entry := range entries {
		if hmac.Equal([]byte(entry.OwnerTag), []byte(ownerTag(retroID, memberID, entry.ID))) {
			ids = append(ids, entry.ID)
		}
	}
	return ids
}

func shuffleIDs(ids []domain.ID) error {
	for i := len(ids) - 1; i > 0; i-- {
		j, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return fmt.Errorf("shuffle cards for reveal: %w", err)
		}
		ids[i], ids[j.Int64()] = ids[j.Int64()], ids[i]
	}
	return nil
}
