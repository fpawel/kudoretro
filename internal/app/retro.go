package app

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fpawel/kudoretro/internal/domain"
)

type RetroRepository interface {
	CreateRetrospective(context.Context, domain.Retrospective, []domain.RetroColumn) error
	ListRetrospectives(context.Context, domain.ID) ([]domain.Retrospective, error)
	GetRetroBoard(context.Context, domain.ID, domain.ID) (domain.RetroBoard, error)
	EnsureTeamRetrospective(context.Context, domain.ID, domain.ID) error
	CreateCard(context.Context, domain.ID, string, domain.Card) error
	ListOwnedCards(context.Context, domain.ID, domain.ID, []string) ([]domain.Card, error)
	UpdateOwnedCard(context.Context, domain.ID, domain.ID, domain.ID, []string, string) (string, error)
	DeleteOwnedCard(context.Context, domain.ID, domain.ID, domain.ID, string, []string) (domain.ID, string, error)
	RevealCards(context.Context, domain.ID, domain.ID, func([]domain.ID) error) error
	CreateKudos(context.Context, domain.ID, string, string, domain.Kudos) error
	ListOwnedKudos(context.Context, domain.ID, domain.ID, []string) ([]domain.Kudos, error)
	UpdateOwnedKudos(context.Context, domain.ID, domain.ID, domain.ID, []string, func(domain.ID) string, string, string) (string, error)
	DeleteOwnedKudos(context.Context, domain.ID, domain.ID, domain.ID, string, []string, func(domain.ID) string) (domain.ID, string, error)
	QuotaUsage(context.Context, domain.ID, string) (map[domain.ID]int, error)
}

type BoardEventPublisher interface {
	PublishBoardChanged(context.Context, domain.ID)
}

type RetroService struct {
	repository RetroRepository
	teams      *TeamService
	events     BoardEventPublisher
	cookieKey  []byte
	rateLimit  *creationRateLimiter
}

func NewRetroService(repository RetroRepository, teams *TeamService, events BoardEventPublisher, cookieSecret string, now func() time.Time) *RetroService {
	return &RetroService{repository: repository, teams: teams, events: events, cookieKey: []byte(cookieSecret), rateLimit: newCreationRateLimiter(now)}
}

func (s *RetroService) Create(ctx context.Context, teamID domain.ID, title string, facilitatorID domain.ID) (domain.Retrospective, error) {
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
	if err := s.repository.CreateRetrospective(ctx, retro, columns); err != nil {
		return domain.Retrospective{}, fmt.Errorf("create retrospective: %w", err)
	}
	return retro, nil
}

func (s *RetroService) List(ctx context.Context, teamID domain.ID) ([]domain.Retrospective, error) {
	return s.repository.ListRetrospectives(ctx, teamID)
}

func (s *RetroService) Board(ctx context.Context, teamID, retroID domain.ID) (domain.RetroBoard, error) {
	return s.repository.GetRetroBoard(ctx, teamID, retroID)
}

func (s *RetroService) AuthorizeTeam(ctx context.Context, teamID, retroID domain.ID) error {
	return s.repository.EnsureTeamRetrospective(ctx, teamID, retroID)
}

func (s *RetroService) AddCard(ctx context.Context, memberID, retroID, columnID domain.ID, body string) (domain.Card, string, error) {
	body = strings.TrimSpace(body)
	if body == "" || utf8.RuneCountInString(body) > 2000 {
		return domain.Card{}, "", ErrInvalidCard
	}
	commitRate, err := s.rateLimit.reserve(retroID, memberID)
	if err != nil {
		return domain.Card{}, "", err
	}
	committed := false
	defer func() {
		if !committed {
			commitRate(false)
		}
	}()
	token := randomToken()
	card := domain.Card{ID: domain.NewID(), RetroID: retroID, ColumnID: columnID, Body: body, EditTokenHash: hashEditToken(token)}
	if err := s.repository.CreateCard(ctx, memberID, s.quotaOwnerKey(retroID, memberID), card); err != nil {
		return domain.Card{}, "", fmt.Errorf("create card: %w", err)
	}
	commitRate(true)
	committed = true
	s.events.PublishBoardChanged(ctx, retroID)
	card.EditTokenHash = ""
	return card, token, nil
}

func (s *RetroService) OwnCards(ctx context.Context, teamID, retroID domain.ID, tokens []string) ([]domain.Card, error) {
	hashes := make([]string, 0, len(tokens))
	for _, token := range tokens {
		hashes = append(hashes, hashEditToken(token))
	}
	return s.repository.ListOwnedCards(ctx, teamID, retroID, hashes)
}

func (s *RetroService) UpdateOwnedCard(ctx context.Context, memberID, retroID, cardID domain.ID, tokens []string, body string) (string, error) {
	body = strings.TrimSpace(body)
	if body == "" || utf8.RuneCountInString(body) > 2000 {
		return "", ErrInvalidCard
	}
	hashes := tokenHashes(tokens)
	matchedHash, err := s.repository.UpdateOwnedCard(ctx, memberID, retroID, cardID, hashes, body)
	if err != nil {
		return "", err
	}
	s.events.PublishBoardChanged(ctx, retroID)
	return matchingToken(tokens, matchedHash), nil
}

func (s *RetroService) DeleteOwnedCard(ctx context.Context, memberID, retroID, cardID domain.ID, tokens []string) (string, error) {
	_, matchedHash, err := s.repository.DeleteOwnedCard(ctx, memberID, retroID, cardID, s.quotaOwnerKey(retroID, memberID), tokenHashes(tokens))
	if err != nil {
		return "", err
	}
	s.events.PublishBoardChanged(ctx, retroID)
	return matchingToken(tokens, matchedHash), nil
}

func (s *RetroService) AddKudos(ctx context.Context, memberID, retroID, columnID, recipientID domain.ID, message string) (domain.Kudos, string, error) {
	message = strings.TrimSpace(message)
	if message == "" || utf8.RuneCountInString(message) > 500 || memberID == recipientID {
		return domain.Kudos{}, "", ErrInvalidRetro
	}
	commitRate, err := s.rateLimit.reserve(retroID, memberID)
	if err != nil {
		return domain.Kudos{}, "", err
	}
	committed := false
	defer func() {
		if !committed {
			commitRate(false)
		}
	}()
	token := randomToken()
	kudos := domain.Kudos{ID: domain.NewID(), RetroID: retroID, ColumnID: columnID, RecipientMemberID: recipientID, Message: message, EditTokenHash: hashEditToken(token)}
	if err := s.repository.CreateKudos(ctx, memberID, s.quotaOwnerKey(retroID, memberID), s.kudosPairKey(retroID, memberID, recipientID), kudos); err != nil {
		return domain.Kudos{}, "", fmt.Errorf("create kudos: %w", err)
	}
	commitRate(true)
	committed = true
	s.events.PublishBoardChanged(ctx, retroID)
	kudos.EditTokenHash = ""
	return kudos, token, nil
}

func (s *RetroService) OwnKudos(ctx context.Context, teamID, retroID domain.ID, tokens []string) ([]domain.Kudos, error) {
	return s.repository.ListOwnedKudos(ctx, teamID, retroID, tokenHashes(tokens))
}

func (s *RetroService) UpdateOwnedKudos(ctx context.Context, memberID, retroID, kudosID domain.ID, tokens []string, recipientID domain.ID, message string) (string, error) {
	message = strings.TrimSpace(message)
	if message == "" || utf8.RuneCountInString(message) > 500 || memberID == recipientID {
		return "", ErrNotFound
	}
	keyForRecipient := func(id domain.ID) string { return s.kudosPairKey(retroID, memberID, id) }
	matchedHash, err := s.repository.UpdateOwnedKudos(ctx, memberID, retroID, kudosID, tokenHashes(tokens), keyForRecipient, string(recipientID), message)
	if err != nil {
		return "", err
	}
	s.events.PublishBoardChanged(ctx, retroID)
	return matchingToken(tokens, matchedHash), nil
}

func (s *RetroService) DeleteOwnedKudos(ctx context.Context, memberID, retroID, kudosID domain.ID, tokens []string) (string, error) {
	keyForRecipient := func(id domain.ID) string { return s.kudosPairKey(retroID, memberID, id) }
	_, matchedHash, err := s.repository.DeleteOwnedKudos(ctx, memberID, retroID, kudosID, s.quotaOwnerKey(retroID, memberID), tokenHashes(tokens), keyForRecipient)
	if err != nil {
		return "", err
	}
	s.events.PublishBoardChanged(ctx, retroID)
	return matchingToken(tokens, matchedHash), nil
}

func (s *RetroService) Reveal(ctx context.Context, teamID, retroID domain.ID) error {
	if err := s.repository.RevealCards(ctx, teamID, retroID, shuffleIDs); err != nil {
		return fmt.Errorf("reveal retrospective cards: %w", err)
	}
	s.rateLimit.clearRetro(retroID)
	s.events.PublishBoardChanged(ctx, retroID)
	return nil
}

func (s *RetroService) QuotaUsage(ctx context.Context, retroID, memberID domain.ID) (map[domain.ID]int, error) {
	return s.repository.QuotaUsage(ctx, retroID, s.quotaOwnerKey(retroID, memberID))
}

func (s *RetroService) quotaOwnerKey(retroID, memberID domain.ID) string {
	return s.hmacKey("quota|" + string(retroID) + "|" + string(memberID))
}

// EditTokenCookieSuffix связывает cookie с участником и ретро.
func (s *RetroService) EditTokenCookieSuffix(retroID, memberID domain.ID) string {
	return s.hmacKey("edit-cookie|" + string(retroID) + "|" + string(memberID))[:16]
}

func (s *RetroService) kudosPairKey(retroID, senderID, recipientID domain.ID) string {
	return s.hmacKey("kudos-pair|" + string(retroID) + "|" + string(senderID) + "|" + string(recipientID))
}

func (s *RetroService) hmacKey(value string) string {
	mac := hmac.New(sha256.New, s.cookieKey)
	_, _ = mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

func tokenHashes(tokens []string) []string {
	hashes := make([]string, 0, len(tokens))
	for _, token := range tokens {
		hashes = append(hashes, hashEditToken(token))
	}
	return hashes
}

func matchingToken(tokens []string, targetHash string) string {
	for _, token := range tokens {
		if hashEditToken(token) == targetHash {
			return token
		}
	}
	return ""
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

func hashEditToken(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}
