package app

import (
	"context"
	"errors"
	"fmt"
	mathrand "math/rand"
	"strings"

	"github.com/fpawel/kudoretro/internal/domain"
)

var (
	demoMemberNames = [...]string{
		"Анна Смирнова", "Иван Петров", "Мария Соколова", "Алексей Волков", "Елена Морозова",
		"Дмитрий Новиков", "Ольга Фёдорова", "Сергей Павлов", "Наталья Козлова", "Андрей Лебедев",
		"Татьяна Семёнова", "Михаил Егоров", "Ирина Никитина", "Павел Кузнецов", "Екатерина Орлова",
		"Максим Андреев", "Светлана Макарова", "Артём Захаров", "Юлия Зайцева", "Роман Соловьёв",
		"Алина Борисова", "Владимир Яковлев", "Дарья Григорьева", "Никита Романов", "Вера Воробьёва",
		"Кирилл Сергеев", "Людмила Крылова", "Егор Павлов", "Полина Максимова", "Виктор Фролов",
		"Ксения Жукова", "Константин Васильев", "Марина Смирнова", "Глеб Миронов", "Анастасия Белова",
		"Тимур Комаров", "Надежда Гусева", "Василий Титов", "Валерия Киселёва", "Олег Шестаков",
		"Кристина Рыбакова", "Борис Цветков", "Софья Калашникова", "Антон Мельников", "Алёна Абрамова",
		"Илья Данилов", "Лариса Савельева", "Ярослав Котов", "Мила Гончарова", "Степан Афанасьев",
	}
	demoCardTexts = [...]string{
		"Релиз прошёл спокойно",
		"Тесты поймали регрессию до выкладки",
		"Ревью стало заметно быстрее",
		"Хорошо провели онбординг нового коллеги",
		"Созвоны стали короче и предметнее",
		"Дежурный быстро разобрал инцидент",
		"Документация помогла поддержке самостоятельно проверить настройки перед релизом",
		"Разделили большой merge request на небольшие части, и обсуждение стало проще",
		"На этой неделе мы заранее договорились о критериях готовности и меньше возвращались к задачам",
		"После инцидента добавили проверку алертов\nи обновили инструкцию дежурного",
		"Было удобно работать с новым тестовым стендом",
		"Сборка стала быстрее",
		"Планирование без спешки",
		"Интеграционные тесты стабилизировались после устранения гонки в фикстурах",
		"Пара коротких созвонов помогла синхронизировать API и фронтенд\n\nРешение зафиксировали в документации",
		"Обновили runbook для релиза и добавили понятный откат",
		"Проверка логов заняла меньше времени",
		"Получили раннюю обратную связь от поддержки",
		"Ревью заметило крайний случай с пустым вводом",
		"Онбординг: окружение за один день",
	}
	demoKudosTexts = [...]string{
		"Спасибо за быстрое ревью",
		"Помог разобраться с тестами",
		"Спокойно провёл релиз",
		"Подхватил дежурство",
		"Классно объяснил контекст",
		"Спасибо за помощь с онбордингом",
		"Нашёл причину сбоя до созвона",
		"Подготовил понятный план отката",
		"Помог поддержке проверить исправление",
		"Внимательно посмотрел миграцию",
		"Собрал полезные заметки после инцидента",
		"Поддержал обсуждение и помог выбрать простой вариант",
		"Спасибо, что подхватил дежурство\nи довёл инцидент до решения",
		"Помог с онбордингом\nи ответил на вопросы по окружению",
	}
)

type DemoMemberLogin struct {
	Name string
	URL  string
}

type DemoTeamResult struct {
	Team     Team
	Password string
	Members  []DemoMemberLogin
}

type DemoTeamService struct {
	teams  *TeamService
	logins *LoginService
	retros DemoRetroService
}

type DemoRetroService interface {
	Create(context.Context, domain.ID, string, domain.ID) (domain.Retrospective, error)
	Board(context.Context, domain.ID, domain.ID) (domain.RetroBoard, error)
	AddCard(context.Context, domain.ID, domain.ID, domain.ID, string) (domain.Card, error)
	AddKudos(context.Context, domain.ID, domain.ID, domain.ID, domain.ID, string) (domain.Kudos, error)
	RevealWithSeed(context.Context, domain.ID, domain.ID, int64, map[domain.ID]string) error
}

func NewDemoTeamService(teams *TeamService, logins *LoginService, retros DemoRetroService) *DemoTeamService {
	return &DemoTeamService{teams: teams, logins: logins, retros: retros}
}

func (s *DemoTeamService) Create(ctx context.Context, name string, memberCount int, baseURL string) (DemoTeamResult, error) {
	if memberCount < 1 || memberCount > len(demoMemberNames) {
		return DemoTeamResult{}, ErrInvalidDemoMemberCount
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return DemoTeamResult{}, ErrBaseURLRequired
	}
	if _, err := s.teams.repository.FindTeamByName(ctx, strings.TrimSpace(name)); err == nil {
		return DemoTeamResult{}, ErrTeamAlreadyExists
	} else if !errors.Is(err, ErrNotFound) {
		return DemoTeamResult{}, fmt.Errorf("check demo team name: %w", err)
	}

	team, password, err := s.teams.CreateTeam(ctx, name)
	if err != nil {
		if _, findErr := s.teams.repository.FindTeamByName(ctx, strings.TrimSpace(name)); findErr == nil {
			return DemoTeamResult{}, ErrTeamAlreadyExists
		}
		return DemoTeamResult{}, err
	}
	result := DemoTeamResult{Team: team, Password: password, Members: make([]DemoMemberLogin, 0, memberCount)}
	members := make([]Member, 0, memberCount)
	for index := 0; index < memberCount; index++ {
		memberName := demoMemberNames[index]
		email := fmt.Sprintf("member%02d@kudoretro.test", index+1)
		member, addErr := s.teams.AddMember(ctx, team.ID, memberName, email)
		if addErr != nil {
			return DemoTeamResult{}, fmt.Errorf("add demo member %d: %w", index+1, addErr)
		}
		link, linkErr := s.logins.CreateManualLoginLink(ctx, team.ID, member.ID, baseURL)
		if linkErr != nil {
			return DemoTeamResult{}, fmt.Errorf("create login link for demo member %d: %w", index+1, linkErr)
		}
		result.Members = append(result.Members, DemoMemberLogin{Name: member.DisplayName, URL: link})
		members = append(members, member)
	}
	if err := s.seedRetrospectives(ctx, team.ID, members); err != nil {
		return DemoTeamResult{}, fmt.Errorf("seed demo retrospectives: %w", err)
	}
	return result, nil
}

func (s *DemoTeamService) seedRetrospectives(ctx context.Context, teamID domain.ID, members []Member) error {
	random := mathrand.New(mathrand.NewSource(demoRandomSeed))
	for index, title := range []string{"Спринт 1", "Спринт 2", "Спринт 3"} {
		facilitator := members[index%len(members)]
		retro, err := s.retros.Create(ctx, teamID, title, facilitator.ID)
		if err != nil {
			return fmt.Errorf("create %s: %w", title, err)
		}
		board, err := s.retros.Board(ctx, teamID, retro.ID)
		if err != nil {
			return fmt.Errorf("load %s board: %w", title, err)
		}
		regularColumns := make([]domain.RetroColumn, 0, 2)
		var kudosColumn domain.ID
		for _, column := range board.Columns {
			if column.Kind == domain.ColumnKudos {
				kudosColumn = column.ID
			} else {
				regularColumns = append(regularColumns, column)
			}
		}
		if index < 2 {
			stableOrder, err := s.seedPastRetro(ctx, teamID, retro.ID, regularColumns, kudosColumn, members, random)
			if err != nil {
				return fmt.Errorf("fill %s: %w", title, err)
			}
			if err := s.retros.RevealWithSeed(ctx, teamID, retro.ID, demoRandomSeed+int64(index), stableOrder); err != nil {
				return fmt.Errorf("reveal %s: %w", title, err)
			}
			continue
		}
		if err := s.seedCurrentRetro(ctx, retro.ID, regularColumns, kudosColumn, members, random); err != nil {
			return fmt.Errorf("fill current retro: %w", err)
		}
	}
	return nil
}

func (s *DemoTeamService) seedPastRetro(ctx context.Context, teamID, retroID domain.ID, columns []domain.RetroColumn, kudosColumn domain.ID, members []Member, random *mathrand.Rand) (map[domain.ID]string, error) {
	stableOrder := make(map[domain.ID]string)
	textIndex := 0
	for _, column := range columns {
		order := random.Perm(len(members))
		count := min(8, len(order))
		for _, memberIndex := range order[:count] {
			member := members[memberIndex]
			body := demoCardTexts[textIndex%len(demoCardTexts)]
			textIndex++
			card, err := s.retros.AddCard(ctx, member.ID, retroID, column.ID, body)
			if err != nil {
				return nil, fmt.Errorf("add card in column %s: %w", column.ID, err)
			}
			stableOrder[card.ID] = "card|" + body
		}
	}
	if err := s.seedPastKudos(ctx, retroID, kudosColumn, members, random, stableOrder); err != nil {
		return nil, err
	}
	return stableOrder, nil
}

func (s *DemoTeamService) seedPastKudos(ctx context.Context, retroID, kudosColumn domain.ID, members []Member, random *mathrand.Rand, stableOrder map[domain.ID]string) error {
	if len(members) < 2 {
		return nil
	}
	recipientOrder := random.Perm(len(members))
	recipientCount := min(4, len(members))
	desiredCounts := []int{3, 2, 2, 1}
	if len(members) < 4 {
		for index := range desiredCounts {
			desiredCounts[index] = len(members) - 1
		}
	}
	senderCounts := make(map[domain.ID]int)
	usedPairs := make(map[[2]domain.ID]bool)
	textIndex := 0
	for recipientIndex := 0; recipientIndex < recipientCount; recipientIndex++ {
		recipient := members[recipientOrder[recipientIndex]]
		for count := 0; count < desiredCounts[recipientIndex]; count++ {
			senderOrder := random.Perm(len(members))
			created := false
			for _, senderIndex := range senderOrder {
				sender := members[senderIndex]
				pair := [2]domain.ID{sender.ID, recipient.ID}
				if sender.ID == recipient.ID || senderCounts[sender.ID] >= MaxKudosPerMember || usedPairs[pair] {
					continue
				}
				message := demoKudosTexts[textIndex%len(demoKudosTexts)]
				kudos, err := s.retros.AddKudos(ctx, sender.ID, retroID, kudosColumn, recipient.ID, message)
				if err != nil {
					return fmt.Errorf("add kudos for member %s: %w", recipient.ID, err)
				}
				stableOrder[kudos.ID] = "kudos|" + recipient.DisplayName + "|" + message
				textIndex++
				senderCounts[sender.ID]++
				usedPairs[pair] = true
				created = true
				break
			}
			if !created {
				break
			}
		}
	}
	return nil
}

func (s *DemoTeamService) seedCurrentRetro(ctx context.Context, retroID domain.ID, columns []domain.RetroColumn, kudosColumn domain.ID, members []Member, random *mathrand.Rand) error {
	activeOrder := random.Perm(len(members))
	activeCount := min(6, len(activeOrder))
	active := make([]Member, activeCount)
	for index, memberIndex := range activeOrder[:activeCount] {
		active[index] = members[memberIndex]
	}
	if activeCount == 0 {
		return nil
	}
	textIndex := 0
	for index, member := range active {
		column := columns[index%len(columns)]
		cardCount := 1
		if index == 1 {
			cardCount = MaxCardsPerMemberPerColumn
		}
		if index >= 4 {
			cardCount = 0
		}
		for count := 0; count < cardCount; count++ {
			if _, err := s.retros.AddCard(ctx, member.ID, retroID, column.ID, demoCardTexts[textIndex%len(demoCardTexts)]); err != nil {
				return fmt.Errorf("add current card: %w", err)
			}
			textIndex++
		}
	}
	if activeCount == 1 {
		return nil
	}
	first := active[0]
	kudosCount := min(MaxKudosPerMember, activeCount-1)
	for index := 1; index <= kudosCount; index++ {
		recipient := active[index%activeCount]
		if _, err := s.retros.AddKudos(ctx, first.ID, retroID, kudosColumn, recipient.ID, demoKudosTexts[index%len(demoKudosTexts)]); err != nil {
			return fmt.Errorf("add current kudos: %w", err)
		}
	}
	for index := 1; index < activeCount; index++ {
		sender, recipient := active[index], first
		if _, err := s.retros.AddKudos(ctx, sender.ID, retroID, kudosColumn, recipient.ID, demoKudosTexts[(index+3)%len(demoKudosTexts)]); err != nil {
			return fmt.Errorf("add current kudos: %w", err)
		}
	}
	return nil
}

const demoRandomSeed int64 = 241208
