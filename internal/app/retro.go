package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fpawel/kudoretro/internal/domain"
)

var (
	ErrInvalidRetro = errors.New("invalid retrospective")
	ErrInvalidKudos = errors.New("invalid kudos")
	ErrKudosToSelf  = errors.New("kudos cannot be sent to yourself")
)

type RetroRepository interface {
	CreateRetrospective(context.Context, domain.Retrospective, []domain.RetroColumn) error
	ListRetrospectives(context.Context, domain.ID) ([]domain.Retrospective, error)
	GetRetroBoard(context.Context, domain.ID, domain.ID) (domain.RetroBoard, error)
	EnsureTeamRetrospective(context.Context, domain.ID, domain.ID) error
	CreateCard(context.Context, domain.ID, domain.Card) error
	ListOwnedCards(context.Context, domain.ID, domain.ID, []string) ([]domain.Card, error)
	UpdateCard(context.Context, domain.ID, domain.ID, domain.ID, string, string) error
	DeleteCard(context.Context, domain.ID, domain.ID, domain.ID, string) error
	CreateKudos(context.Context, domain.ID, domain.Kudos) error
	ListOwnedKudos(context.Context, domain.ID, domain.ID, []string) ([]domain.Kudos, error)
	UpdateKudos(context.Context, domain.ID, domain.ID, domain.ID, domain.ID, domain.ID, string, string) error
	DeleteKudos(context.Context, domain.ID, domain.ID, domain.ID, domain.ID, string) error
	RevealEntries(context.Context, domain.ID, domain.ID, func([]domain.ID, []domain.ID) error) error
}

type BoardEventPublisher interface {
	PublishBoardChanged(context.Context, domain.ID)
}

type RetroService struct {
	repository RetroRepository
	teams      *TeamService
	events     BoardEventPublisher
}

func NewRetroService(repository RetroRepository, teams *TeamService, events BoardEventPublisher) *RetroService {
	return &RetroService{repository: repository, teams: teams, events: events}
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
		return domain.Card{}, "", errors.New("card text must contain between 1 and 2000 characters")
	}
	token := randomToken()
	card := domain.Card{ID: domain.NewID(), RetroID: retroID, ColumnID: columnID, Body: body, EditTokenHash: hashEditToken(token)}
	if err := s.repository.CreateCard(ctx, memberID, card); err != nil {
		return domain.Card{}, "", fmt.Errorf("create card: %w", err)
	}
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
	for _, token := range tokens {
		if err := s.UpdateCard(ctx, memberID, retroID, cardID, token, body); err == nil {
			return token, nil
		}
	}
	return "", ErrNotFound
}

func (s *RetroService) DeleteOwnedCard(ctx context.Context, memberID, retroID, cardID domain.ID, tokens []string) (string, error) {
	for _, token := range tokens {
		if err := s.DeleteCard(ctx, memberID, retroID, cardID, token); err == nil {
			return token, nil
		}
	}
	return "", ErrNotFound
}

func (s *RetroService) AddKudos(ctx context.Context, teamID, senderID, retroID, columnID, recipientID domain.ID, message string) (domain.Kudos, string, error) {
	message = strings.TrimSpace(message)
	if message == "" || utf8.RuneCountInString(message) > 1000 {
		return domain.Kudos{}, "", fmt.Errorf("%w: message must contain between 1 and 1000 characters", ErrInvalidKudos)
	}
	if senderID == recipientID {
		return domain.Kudos{}, "", ErrKudosToSelf
	}
	if _, err := s.teams.ValidateMemberSession(ctx, teamID, senderID); err != nil {
		return domain.Kudos{}, "", fmt.Errorf("%w: sender must be an active team member", ErrInvalidKudos)
	}
	recipient, err := s.teams.ValidateMemberSession(ctx, teamID, recipientID)
	if err != nil {
		return domain.Kudos{}, "", fmt.Errorf("%w: recipient must be an active team member", ErrInvalidKudos)
	}
	token := randomToken()
	kudos := domain.Kudos{ID: domain.NewID(), RetroID: retroID, ColumnID: columnID, RecipientMemberID: recipientID, RecipientName: recipient.DisplayName, Message: message, EditTokenHash: hashEditToken(token)}
	if err := s.repository.CreateKudos(ctx, senderID, kudos); err != nil {
		return domain.Kudos{}, "", fmt.Errorf("create kudos: %w", err)
	}
	s.events.PublishBoardChanged(ctx, retroID)
	kudos.EditTokenHash = ""
	return kudos, token, nil
}

func (s *RetroService) OwnKudos(ctx context.Context, teamID, retroID domain.ID, tokens []string) ([]domain.Kudos, error) {
	hashes := make([]string, 0, len(tokens))
	for _, token := range tokens {
		hashes = append(hashes, hashEditToken(token))
	}
	return s.repository.ListOwnedKudos(ctx, teamID, retroID, hashes)
}

func (s *RetroService) UpdateOwnedKudos(ctx context.Context, teamID, senderID, retroID, kudosID, recipientID domain.ID, tokens []string, message string) (string, error) {
	message = strings.TrimSpace(message)
	if message == "" || utf8.RuneCountInString(message) > 1000 {
		return "", ErrInvalidKudos
	}
	if recipientID != "" && senderID == recipientID {
		return "", ErrKudosToSelf
	}
	if recipientID != "" {
		if _, err := s.teams.ValidateMemberSession(ctx, teamID, recipientID); err != nil {
			return "", ErrInvalidKudos
		}
	}
	for _, token := range tokens {
		if err := s.repository.UpdateKudos(ctx, teamID, senderID, retroID, kudosID, recipientID, hashEditToken(token), message); err == nil {
			s.events.PublishBoardChanged(ctx, retroID)
			return token, nil
		}
	}
	return "", ErrNotFound
}

func (s *RetroService) DeleteOwnedKudos(ctx context.Context, teamID, senderID, retroID, kudosID domain.ID, tokens []string) (string, error) {
	for _, token := range tokens {
		if err := s.repository.DeleteKudos(ctx, teamID, senderID, retroID, kudosID, hashEditToken(token)); err == nil {
			s.events.PublishBoardChanged(ctx, retroID)
			return token, nil
		}
	}
	return "", ErrNotFound
}

func (s *RetroService) UpdateCard(ctx context.Context, memberID, retroID, cardID domain.ID, token, body string) error {
	body = strings.TrimSpace(body)
	if body == "" || utf8.RuneCountInString(body) > 2000 {
		return errors.New("card text must contain between 1 and 2000 characters")
	}
	if err := s.repository.UpdateCard(ctx, memberID, retroID, cardID, hashEditToken(token), body); err != nil {
		return fmt.Errorf("update card: %w", err)
	}
	s.events.PublishBoardChanged(ctx, retroID)
	return nil
}

func (s *RetroService) DeleteCard(ctx context.Context, memberID, retroID, cardID domain.ID, token string) error {
	if err := s.repository.DeleteCard(ctx, memberID, retroID, cardID, hashEditToken(token)); err != nil {
		return fmt.Errorf("delete card: %w", err)
	}
	s.events.PublishBoardChanged(ctx, retroID)
	return nil
}

func (s *RetroService) Reveal(ctx context.Context, teamID, retroID domain.ID) error {
	if err := s.repository.RevealEntries(ctx, teamID, retroID, shuffleEntries); err != nil {
		return fmt.Errorf("reveal retrospective entries: %w", err)
	}
	s.events.PublishBoardChanged(ctx, retroID)
	return nil
}

func shuffleEntries(cards, kudos []domain.ID) error {
	if err := shuffleIDs(cards); err != nil {
		return err
	}
	return shuffleIDs(kudos)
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
