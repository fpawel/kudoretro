package app

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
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
	VoteCard  VoteEntryKind = "card"
	VoteTheme VoteEntryKind = "theme"
)

type VoteEntry struct {
	Kind VoteEntryKind
	ID   domain.ID
}

type VotingStatus struct {
	Budget         int
	Used           int
	Done           int
	Participants   int
	OwnVotes       map[VoteEntry]int
	NotDoneMembers []Member
	IsDone         bool
}

type VotingRepository interface {
	StartVoting(context.Context, domain.ID, domain.ID, int) error
	ChangeVote(context.Context, domain.ID, domain.ID, domain.ID, string, VoteEntry, bool) error
	SetVotingDone(context.Context, domain.ID, domain.ID, domain.ID, bool) error
	FinishVoting(context.Context, domain.ID, domain.ID) error
	VotingStatus(context.Context, domain.ID, domain.ID, domain.ID, string, bool) (VotingStatus, error)
}

type RetroRepository interface {
	CreateRetrospective(context.Context, *domain.Retrospective, []domain.RetroColumn) error
	ListRetrospectives(context.Context, domain.ID) ([]domain.Retrospective, error)
	GetRetroBoard(context.Context, domain.ID, domain.ID) (domain.RetroBoard, error)
	EnsureTeamRetrospective(context.Context, domain.ID, domain.ID) error
	CreateCard(context.Context, domain.ID, string, *domain.Card) error
	ListCardOwnerTags(context.Context, domain.ID, domain.ID) ([]domain.EntryOwnerTag, error)
	ListOwnedCards(context.Context, domain.ID, domain.ID, []domain.ID) ([]domain.Card, error)
	UpdateOwnedCard(context.Context, domain.ID, domain.ID, domain.ID, string, string) error
	DeleteOwnedCard(context.Context, domain.ID, domain.ID, domain.ID, string, string) error
	RevealCards(context.Context, domain.ID, domain.ID, func([]domain.ID) error) error
	CreateKudos(context.Context, domain.ID, string, string, *domain.Kudos) error
	ListKudosOwnerTags(context.Context, domain.ID, domain.ID) ([]domain.EntryOwnerTag, error)
	ListOwnedKudos(context.Context, domain.ID, domain.ID, []domain.ID) ([]domain.Kudos, error)
	UpdateOwnedKudos(context.Context, domain.ID, domain.ID, domain.ID, string, func(domain.ID) string, string, string) error
	DeleteOwnedKudos(context.Context, domain.ID, domain.ID, domain.ID, string, string, func(domain.ID) string) error
	QuotaUsage(context.Context, domain.ID, string) (map[domain.ID]int, error)
	CollectionProgress(context.Context, domain.ID) (CollectionProgress, error)
	GroupEntries(context.Context, domain.ID, domain.ID, domain.ID, GroupingEntry, GroupingEntry) error
	RemoveCardFromGroup(context.Context, domain.ID, domain.ID, domain.ID, domain.ID) error
	UpdateGroupTitle(context.Context, domain.ID, domain.ID, domain.ID, string) error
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
	cookieKey  string
	rateLimit  EntryCreationLimiter
}

func NewRetroService(repository RetroRepository, teams memberSessionValidator, events BoardEventPublisher, cookieSecret string, rateLimit EntryCreationLimiter) RetroService {
	return RetroService{repository: repository, teams: teams, publish: events.PublishBoardChanged, cookieKey: cookieSecret, rateLimit: rateLimit}
}

func (s RetroService) Create(ctx context.Context, teamID domain.ID, title string, facilitatorID domain.ID) (domain.Retrospective, error) {
	title = strings.TrimSpace(title)
	if title == "" || utf8.RuneCountInString(title) > 160 {
		return domain.Retrospective{}, fmt.Errorf("%w: title must contain between 1 and 160 characters", ErrInvalidRetro)
	}
	if _, err := s.teams.ValidateMemberSession(ctx, teamID, facilitatorID); err != nil {
		return domain.Retrospective{}, fmt.Errorf("%w: facilitator must be an active team member", ErrInvalidRetro)
	}
	now := time.Now().UTC()
	retro := domain.Retrospective{ID: domain.NewID(), TeamID: teamID, Title: title, Phase: domain.PhaseCollect, FacilitatorMemberID: facilitatorID, CreatedAt: now}
	columns := []domain.RetroColumn{
		{ID: domain.NewID(), RetroID: retro.ID, Title: "Что прошло хорошо?", Kind: domain.ColumnRegular, Position: 0},
		{ID: domain.NewID(), RetroID: retro.ID, Title: "Что можно улучшить?", Kind: domain.ColumnRegular, Position: 1},
		{ID: domain.NewID(), RetroID: retro.ID, Title: "Kudos", Kind: domain.ColumnKudos, Position: 2},
	}
	if err := s.repository.CreateRetrospective(ctx, &retro, columns); err != nil {
		return domain.Retrospective{}, fmt.Errorf("create retrospective: %w", err)
	}
	return retro, nil
}

func (s RetroService) List(ctx context.Context, teamID domain.ID) ([]domain.Retrospective, error) {
	return s.repository.ListRetrospectives(ctx, teamID)
}

func (s RetroService) Board(ctx context.Context, teamID, retroID domain.ID) (domain.RetroBoard, error) {
	return s.repository.GetRetroBoard(ctx, teamID, retroID)
}

func (s RetroService) AuthorizeTeam(ctx context.Context, teamID, retroID domain.ID) error {
	return s.repository.EnsureTeamRetrospective(ctx, teamID, retroID)
}

func (s RetroService) AddCard(ctx context.Context, memberID, retroID, columnID domain.ID, body string) (domain.Card, error) {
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
	card.OwnerTag = s.entryOwnerTag(retroID, memberID, card.ID)
	if err := s.repository.CreateCard(ctx, memberID, s.quotaOwnerKey(retroID, memberID), &card); err != nil {
		return domain.Card{}, fmt.Errorf("create card: %w", err)
	}
	commitRate(true)
	committed = true
	s.publish(ctx, retroID)
	card.OwnerTag = ""
	return card, nil
}

func (s RetroService) OwnCards(ctx context.Context, teamID, retroID, memberID domain.ID) ([]domain.Card, error) {
	tags, err := s.repository.ListCardOwnerTags(ctx, teamID, retroID)
	if err != nil {
		return nil, err
	}
	ids := matchingOwnerIDs(tags, retroID, memberID, s.entryOwnerTag)
	return s.repository.ListOwnedCards(ctx, teamID, retroID, ids)
}

func (s RetroService) UpdateOwnedCard(ctx context.Context, memberID, retroID, cardID domain.ID, body string) error {
	body = normalizeEntryText(body)
	if body == "" {
		return ErrEmptyText
	}
	if utf8.RuneCountInString(body) > 2000 {
		return ErrInvalidCard
	}
	if err := s.repository.UpdateOwnedCard(ctx, memberID, retroID, cardID, s.entryOwnerTag(retroID, memberID, cardID), body); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) DeleteOwnedCard(ctx context.Context, memberID, retroID, cardID domain.ID) error {
	if err := s.repository.DeleteOwnedCard(ctx, memberID, retroID, cardID, s.quotaOwnerKey(retroID, memberID), s.entryOwnerTag(retroID, memberID, cardID)); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) AddKudos(ctx context.Context, memberID, retroID, columnID, recipientID domain.ID, message string) (domain.Kudos, error) {
	message = normalizeEntryText(message)
	if message == "" {
		return domain.Kudos{}, ErrEmptyText
	}
	if utf8.RuneCountInString(message) > 500 || memberID == recipientID {
		return domain.Kudos{}, ErrInvalidRetro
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
	kudos.OwnerTag = s.entryOwnerTag(retroID, memberID, kudos.ID)
	if err := s.repository.CreateKudos(ctx, memberID, s.quotaOwnerKey(retroID, memberID), s.kudosPairKey(retroID, memberID, recipientID), &kudos); err != nil {
		return domain.Kudos{}, fmt.Errorf("create kudos: %w", err)
	}
	commitRate(true)
	committed = true
	s.publish(ctx, retroID)
	kudos.OwnerTag = ""
	return kudos, nil
}

func (s RetroService) OwnKudos(ctx context.Context, teamID, retroID, memberID domain.ID) ([]domain.Kudos, error) {
	tags, err := s.repository.ListKudosOwnerTags(ctx, teamID, retroID)
	if err != nil {
		return nil, err
	}
	ids := matchingOwnerIDs(tags, retroID, memberID, s.entryOwnerTag)
	return s.repository.ListOwnedKudos(ctx, teamID, retroID, ids)
}

func (s RetroService) UpdateOwnedKudos(ctx context.Context, memberID, retroID, kudosID, recipientID domain.ID, message string) error {
	message = normalizeEntryText(message)
	if message == "" {
		return ErrEmptyText
	}
	if utf8.RuneCountInString(message) > 500 || memberID == recipientID {
		return ErrNotFound
	}
	keyForRecipient := func(id domain.ID) string { return s.kudosPairKey(retroID, memberID, id) }
	if err := s.repository.UpdateOwnedKudos(ctx, memberID, retroID, kudosID, s.entryOwnerTag(retroID, memberID, kudosID), keyForRecipient, string(recipientID), message); err != nil {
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

func (s RetroService) DeleteOwnedKudos(ctx context.Context, memberID, retroID, kudosID domain.ID) error {
	keyForRecipient := func(id domain.ID) string { return s.kudosPairKey(retroID, memberID, id) }
	if err := s.repository.DeleteOwnedKudos(ctx, memberID, retroID, kudosID, s.quotaOwnerKey(retroID, memberID), s.entryOwnerTag(retroID, memberID, kudosID), keyForRecipient); err != nil {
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

func (s RetroService) QuotaUsage(ctx context.Context, retroID, memberID domain.ID) (map[domain.ID]int, error) {
	return s.repository.QuotaUsage(ctx, retroID, s.quotaOwnerKey(retroID, memberID))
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

func SuggestedVoteBudget(items int) int {
	budget := int(math.Round(float64(items) / 3))
	if budget < 1 {
		return 1
	}
	if budget > 5 {
		return 5
	}
	return budget
}

func (s RetroService) StartVoting(ctx context.Context, teamID, retroID domain.ID, budget int) error {
	if budget < 1 || budget > 10 {
		return ErrInvalidVoteBudget
	}
	repository, ok := s.repository.(VotingRepository)
	if !ok {
		return ErrNotFound
	}
	if err := repository.StartVoting(ctx, teamID, retroID, budget); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) Vote(ctx context.Context, teamID, retroID, memberID domain.ID, entry VoteEntry, add bool) error {
	if (entry.Kind != VoteCard && entry.Kind != VoteTheme) || entry.ID == "" {
		return ErrInvalidVote
	}
	repository, ok := s.repository.(VotingRepository)
	if !ok {
		return ErrNotFound
	}
	if err := repository.ChangeVote(ctx, teamID, retroID, memberID, s.voteKey(retroID, memberID), entry, add); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) SetVotingDone(ctx context.Context, teamID, retroID, memberID domain.ID, done bool) error {
	repository, ok := s.repository.(VotingRepository)
	if !ok {
		return ErrNotFound
	}
	if err := repository.SetVotingDone(ctx, teamID, retroID, memberID, done); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) FinishVoting(ctx context.Context, teamID, retroID domain.ID) error {
	repository, ok := s.repository.(VotingRepository)
	if !ok {
		return ErrNotFound
	}
	if err := repository.FinishVoting(ctx, teamID, retroID); err != nil {
		return err
	}
	s.publish(ctx, retroID)
	return nil
}

func (s RetroService) VotingStatus(ctx context.Context, teamID, retroID, memberID domain.ID, isParticipant, includeNames bool) (VotingStatus, error) {
	repository, ok := s.repository.(VotingRepository)
	if !ok {
		return VotingStatus{}, ErrNotFound
	}
	key := ""
	if isParticipant {
		key = s.voteKey(retroID, memberID)
	}
	return repository.VotingStatus(ctx, teamID, retroID, memberID, key, includeNames)
}

func validGroupingEntry(entry GroupingEntry) bool {
	return entry.ID != "" && (entry.Kind == GroupingCard || entry.Kind == GroupingTheme)
}

func (s RetroService) quotaOwnerKey(retroID, memberID domain.ID) string {
	return s.hmacKey("quota|" + string(retroID) + "|" + string(memberID))
}

// entryOwnerTag связывает одну запись с участником через HMAC.
func (s RetroService) entryOwnerTag(retroID, memberID, entryID domain.ID) string {
	return s.hmacKey("owner-tag|" + string(retroID) + "|" + string(memberID) + "|" + string(entryID))
}

func (s RetroService) kudosPairKey(retroID, senderID, recipientID domain.ID) string {
	return s.hmacKey("kudos-pair|" + string(retroID) + "|" + string(senderID) + "|" + string(recipientID))
}

func (s RetroService) voteKey(retroID, memberID domain.ID) string {
	return s.hmacKey("vote|" + string(retroID) + "|" + string(memberID))
}

func (s RetroService) hmacKey(value string) string {
	mac := hmac.New(sha256.New, []byte(s.cookieKey))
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
