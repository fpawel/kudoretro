package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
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
		"Интеграционные тесты часто падали без причины",
		"Ревью больших изменений занимало по несколько дней",
		"Требования менялись уже после начала разработки",
		"Сборка и тесты долго выполнялись в CI",
		"Не было понятно, кто отвечает за выкладку",
		"Документация к API отставала от изменений",
		"Проблемы на тестовом стенде находили слишком поздно",
		"Перед релизом не хватало времени на регрессионную проверку",
		"Задачи возвращались на доработку из-за неясных критериев",
		"Дежурства мешали плановой работе",
	}
	demoKudosTexts = [...]string{
		"Спасибо за быстрый ответ",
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
	demoEnglishMemberNames = [...]string{
		"Anna Smith", "Ivan Petrov", "Maria Sokolova", "Alex Volkov", "Elena Morozova",
		"Dmitry Novak", "Olga Fedorova", "Sergey Pavlov", "Natalia Kozlova", "Andrew Lebedev",
		"Tanya Semyonova", "Mike Egorov", "Irina Nikitina", "Paul Kuznetsov", "Kate Orlova",
		"Max Andreev", "Svetlana Makarova", "Artem Zakharov", "Julia Zaitseva", "Roman Solovyev",
		"Alina Borisova", "Vladimir Yakovlev", "Daria Grigorieva", "Nick Romanov", "Vera Vorobyova",
		"Kirill Sergeev", "Ludmila Krylova", "Egor Pavlov", "Polina Maksimova", "Victor Frolov",
		"Ksenia Zhukova", "Konstantin Vasiliev", "Marina Smirnova", "Gleb Mironov", "Anastasia Belova",
		"Timur Komarov", "Nadia Guseva", "Vasily Titov", "Valeria Kiseleva", "Oleg Shestakov",
		"Kristina Rybakova", "Boris Tsvetkov", "Sofia Kalashnikova", "Anton Melnikov", "Alena Abramova",
		"Ilya Danilov", "Larisa Savelieva", "Yaroslav Kotov", "Mila Goncharova", "Stepan Afanasiev",
	}
	demoEnglishCardTexts = [...]string{
		"The release went smoothly", "Tests caught a regression before deployment", "Reviews got noticeably faster",
		"We gave our new teammate a useful onboarding", "Calls were shorter and more focused", "The on-call engineer resolved an incident quickly",
		"The docs helped support check release settings on their own", "Smaller merge requests made reviews easier",
		"We agreed on acceptance criteria early and reopened fewer tasks", "After the incident we added an alert check and updated the on-call guide",
		"Integration tests failed without a clear reason", "Reviews of large changes took several days",
		"Requirements changed after implementation had started", "CI builds and tests took too long",
		"Release ownership was unclear", "API docs lagged behind code changes",
		"Problems on the test environment surfaced too late", "There was too little time for regression testing before releases",
		"Work came back because acceptance criteria were unclear", "On-call shifts interrupted planned work",
	}
	demoEnglishKudosTexts = [...]string{
		"Thanks for the quick reply", "You helped me understand the tests", "You kept the release calm", "Thanks for covering on-call",
		"Great explanation of the context", "Thanks for helping with onboarding", "You found the cause before the call",
		"The rollback plan was clear", "You helped support verify the fix", "You reviewed the migration carefully",
		"Thanks for the useful incident notes", "You helped us choose a simple approach", "You took the incident through to the fix",
		"Thanks for helping with onboarding and environment questions",
	}
)

type DemoMemberLogin struct {
	Name  string
	Email string
}

type DemoTeamResult struct {
	Team    Team
	Members []DemoMemberLogin
}

type DemoTeamService struct {
	teams   TeamService
	avatars DemoAvatarUploader
	retros  DemoRetroService
}

// DemoAvatarUploader загружает сгенерированный аватар через обычный путь обработки.
type DemoAvatarUploader interface {
	Upload(context.Context, domain.ID, domain.ID, io.Reader, AvatarCrop) error
}

type DemoRetroService interface {
	Create(context.Context, domain.ID, string, domain.ID) (domain.Retrospective, error)
	Board(context.Context, domain.ID, domain.ID) (domain.RetroBoard, error)
	AddCard(context.Context, PersonalKey, domain.ID, domain.ID, domain.ID, string) (domain.Card, error)
	AddKudos(context.Context, PersonalKey, domain.ID, domain.ID, domain.ID, domain.ID, string) (domain.Kudos, error)
	RevealWithSeed(context.Context, domain.ID, domain.ID, int64, map[domain.ID]string) error
	Group(context.Context, domain.ID, domain.ID, GroupingEntry, GroupingEntry) error
	UpdateGroupTitle(context.Context, domain.ID, domain.ID, domain.ID, string) error
	StartVoting(context.Context, domain.ID, domain.ID, int) error
	Vote(context.Context, PersonalKey, domain.ID, domain.ID, domain.ID, VoteEntry, bool) error
	ChangeKudosReaction(context.Context, PersonalKey, domain.ID, domain.ID, domain.ID, domain.ID, KudosReactionKind, bool) (domain.RetroPhase, error)
	AddActionItem(context.Context, domain.ID, domain.ID, string, domain.ID) (domain.ActionItem, error)
	SetActionItemCompleted(context.Context, domain.ID, domain.ID, bool) error
	// SeedDemoVote нужен только для заполнения синтетических голосов демо-ретро.
	SeedDemoVote(context.Context, domain.ID, domain.ID, domain.ID, VoteEntry, bool) error
	SetVotingDone(context.Context, domain.ID, domain.ID, domain.ID, bool) error
	FinishVoting(context.Context, domain.ID, domain.ID) error
	FinishDiscussion(context.Context, domain.ID, domain.ID) error
}

func NewDemoTeamService(teams TeamService, avatars DemoAvatarUploader, retros DemoRetroService) DemoTeamService {
	return DemoTeamService{teams: teams, avatars: avatars, retros: retros}
}

func demoAvatarPNG(index int) ([]byte, error) {
	random := mathrand.New(mathrand.NewSource(demoRandomSeed + int64(index))) //nolint:gosec // Фиксированный seed нужен для воспроизводимого демо, не для секретов.
	backgrounds := []color.RGBA{{112, 177, 220, 255}, {133, 190, 160, 255}, {227, 174, 133, 255}, {177, 157, 213, 255}, {231, 205, 121, 255}, {108, 183, 180, 255}, {224, 143, 157, 255}, {150, 174, 218, 255}, {211, 171, 209, 255}}
	skins := []color.RGBA{{245, 204, 165, 255}, {225, 172, 127, 255}, {199, 137, 96, 255}, {163, 106, 76, 255}, {246, 218, 187, 255}}
	hairs := []color.RGBA{{48, 39, 37, 255}, {89, 55, 37, 255}, {202, 157, 71, 255}, {123, 61, 43, 255}, {45, 54, 72, 255}, {165, 161, 152, 255}}
	canvas := image.NewRGBA(image.Rect(0, 0, 256, 256))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: backgrounds[index%len(backgrounds)]}, image.Point{}, draw.Src)
	skin := skins[random.Intn(len(skins))]
	hair := hairs[random.Intn(len(hairs))]
	drawEllipse(canvas, 128, 132, 79, 94, skin)
	style := random.Intn(6)
	for x := 55; x <= 201; x++ {
		top := 48 + (x-128)*(x-128)/150
		if style == 1 {
			top = 56 + (x-128)*(x-128)/95
		}
		if style == 2 {
			top = 42 + (x-128)*(x-128)/125
		}
		if style == 3 && x > 145 {
			top += 20
		}
		if style == 4 && x < 111 {
			top += 17
		}
		if style == 5 && x > 158 {
			top += 28
		}
		for y := top; y < 111; y++ {
			canvas.Set(x, y, hair)
		}
	}
	if style == 2 || style == 5 {
		drawEllipse(canvas, 52, 126, 16, 49, hair)
		drawEllipse(canvas, 204, 126, 16, 49, hair)
	}
	eye := color.RGBA{42, 42, 48, 255}
	drawEllipse(canvas, 99, 130, 6, 8, eye)
	drawEllipse(canvas, 157, 130, 6, 8, eye)
	for x := 111; x <= 145; x++ {
		y := 171 + (x-128)*(x-128)/28
		canvas.Set(x, y, color.RGBA{137, 55, 58, 255})
	}
	if random.Intn(3) == 0 {
		drawEllipse(canvas, 128, 193, 44, 13, hair)
	}
	if random.Intn(3) == 0 {
		frame := color.RGBA{40, 54, 64, 255}
		for x := 79; x < 119; x++ {
			canvas.Set(x, 123, frame)
			canvas.Set(x, 139, frame)
		}
		for x := 137; x < 177; x++ {
			canvas.Set(x, 123, frame)
			canvas.Set(x, 139, frame)
		}
		for y := 123; y <= 139; y++ {
			canvas.Set(79, y, frame)
			canvas.Set(118, y, frame)
			canvas.Set(137, y, frame)
			canvas.Set(176, y, frame)
		}
		for x := 119; x <= 136; x++ {
			canvas.Set(x, 128, frame)
		}
	}
	var output bytes.Buffer
	if err := png.Encode(&output, canvas); err != nil {
		return nil, fmt.Errorf("encode demo avatar PNG: %w", err)
	}
	return output.Bytes(), nil
}

func drawEllipse(dst *image.RGBA, cx, cy, rx, ry int, fill color.Color) {
	for y := cy - ry; y <= cy+ry; y++ {
		for x := cx - rx; x <= cx+rx; x++ {
			dx, dy := float64(x-cx)/float64(rx), float64(y-cy)/float64(ry)
			if dx*dx+dy*dy <= 1 {
				dst.Set(x, y, fill)
			}
		}
	}
}

func (s DemoTeamService) Create(ctx context.Context, name string, memberCount int) (DemoTeamResult, error) {
	return s.CreateWithLanguage(ctx, name, memberCount, "ru")
}

func (s DemoTeamService) CreateWithLanguage(ctx context.Context, name string, memberCount int, language string) (DemoTeamResult, error) {
	if memberCount < 1 || memberCount > len(demoMemberNames) {
		return DemoTeamResult{}, ErrInvalidDemoMemberCount
	}
	if _, err := s.teams.FindTeamByName(ctx, strings.TrimSpace(name)); err == nil {
		return DemoTeamResult{}, ErrTeamAlreadyExists
	} else if !errors.Is(err, ErrNotFound) {
		return DemoTeamResult{}, fmt.Errorf("check demo team name: %w", err)
	}

	team, err := s.teams.CreateTeamWithLanguage(ctx, name, language)
	if err != nil {
		if _, findErr := s.teams.FindTeamByName(ctx, strings.TrimSpace(name)); findErr == nil {
			return DemoTeamResult{}, ErrTeamAlreadyExists
		}
		return DemoTeamResult{}, err
	}
	result := DemoTeamResult{Team: team, Members: make([]DemoMemberLogin, 0, memberCount)}
	members := make([]Member, 0, memberCount)
	var adminMemberID domain.ID
	for index := 0; index < memberCount; index++ {
		memberName := demoMemberNames[index]
		if language == "en" {
			memberName = demoEnglishMemberNames[index]
		}
		email := fmt.Sprintf("member%02d@kudoretro.test", index+1)
		member, addErr := s.teams.AddMember(ctx, team.ID, memberName, email)
		if addErr != nil {
			return DemoTeamResult{}, fmt.Errorf("add demo member %d: %w", index+1, addErr)
		}
		if index == 0 {
			if err := s.teams.SetMemberAdmin(ctx, team.ID, member.ID, true); err != nil {
				return DemoTeamResult{}, fmt.Errorf("make first demo member administrator: %w", err)
			}
			member.IsAdmin = true
			adminMemberID = member.ID
		}
		jobTitle := []string{"Facilitator", "Product designer", "Backend developer", "QA engineer", "Product manager"}[index%5]
		about := []string{"Keeps the team focused on useful outcomes.", "Enjoys turning feedback into clear next steps.", "Likes small changes and reliable tests."}[index%3]
		if language != "en" {
			jobTitle = []string{"Ведущий ретро", "Дизайнер продукта", "Разработчик", "Инженер по тестированию", "Менеджер продукта"}[index%5]
			about = []string{"Помогает команде двигаться к результату.", "Превращает обратную связь в понятные шаги.", "Ценит небольшие изменения и надёжные тесты."}[index%3]
		}
		if err := s.teams.UpdateMemberJobTitle(ctx, team.ID, adminMemberID, member.ID, jobTitle); err != nil {
			return DemoTeamResult{}, fmt.Errorf("set demo member job title: %w", err)
		}
		if index%3 != 2 {
			if err := s.teams.UpdateMemberAbout(ctx, team.ID, member.ID, member.ID, about); err != nil {
				return DemoTeamResult{}, fmt.Errorf("set demo member about text: %w", err)
			}
		}
		result.Members = append(result.Members, DemoMemberLogin{Name: member.DisplayName, Email: member.Email})
		members = append(members, member)
		if (index+1)%5 != 0 {
			avatar, avatarErr := demoAvatarPNG(index)
			if avatarErr != nil {
				return DemoTeamResult{}, fmt.Errorf("create demo avatar for member %d: %w", index+1, avatarErr)
			}
			if err := s.avatars.Upload(ctx, team.ID, member.ID, bytes.NewReader(avatar), AvatarCrop{}); err != nil {
				return DemoTeamResult{}, fmt.Errorf("create demo avatar for member %d: %w", index+1, err)
			}
		}
	}
	if err := s.seedRetrospectives(ctx, team.ID, members, language); err != nil {
		return DemoTeamResult{}, fmt.Errorf("seed demo retrospectives: %w", err)
	}
	return result, nil
}

func (s DemoTeamService) seedRetrospectives(ctx context.Context, teamID domain.ID, members []Member, language string) error {
	random := mathrand.New(mathrand.NewSource(demoRandomSeed)) //nolint:gosec // Фиксированный seed нужен для воспроизводимого демо, не для секретов.
	titles := []string{"Спринт 1", "Спринт 2", "Спринт 3", "Спринт 4", "Спринт 5"}
	if language == "en" {
		titles = []string{"Sprint 1", "Sprint 2", "Sprint 3", "Sprint 4", "Sprint 5"}
	}
	cardTexts, kudosTexts := demoCardTexts[:], demoKudosTexts[:]
	if language == "en" {
		cardTexts, kudosTexts = demoEnglishCardTexts[:], demoEnglishKudosTexts[:]
	}
	for index, title := range titles {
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
		if index < len(titles)-1 {
			stableOrder, err := s.seedPastRetro(ctx, retro.ID, regularColumns, kudosColumn, members, random, cardTexts, kudosTexts)
			if err != nil {
				return fmt.Errorf("fill %s: %w", title, err)
			}
			if err := s.retros.RevealWithSeed(ctx, teamID, retro.ID, demoRandomSeed+int64(index), stableOrder); err != nil {
				return fmt.Errorf("reveal %s: %w", title, err)
			}
			if len(regularColumns) > 0 {
				if err := s.seedGrouping(ctx, teamID, retro.ID, regularColumns[0].ID, language); err != nil {
					return fmt.Errorf("group cards in %s: %w", title, err)
				}
			}
			if err := s.seedVoting(ctx, teamID, retro.ID, members, true, language); err != nil {
				return fmt.Errorf("seed results in %s: %w", title, err)
			}
			if err := s.retros.FinishDiscussion(ctx, teamID, retro.ID); err != nil {
				return fmt.Errorf("finish demo discussion in %s: %w", title, err)
			}
			continue
		}
		if err := s.seedCurrentRetro(ctx, retro.ID, regularColumns, kudosColumn, members, random, cardTexts, kudosTexts); err != nil {
			return fmt.Errorf("fill current retro: %w", err)
		}
	}
	return nil
}

func (s DemoTeamService) seedVoting(ctx context.Context, teamID, retroID domain.ID, members []Member, finish bool, language string) error {
	board, err := s.retros.Board(ctx, teamID, retroID)
	if err != nil {
		return fmt.Errorf("load voting demo board: %w", err)
	}
	itemsByColumn := make(map[domain.ID][]VoteEntry)
	grouped := make(map[domain.ID]bool)
	for _, theme := range board.Themes {
		itemsByColumn[theme.ColumnID] = append(itemsByColumn[theme.ColumnID], VoteEntry{Kind: VoteTheme, ID: theme.ID})
		for _, card := range theme.Cards {
			grouped[card.ID] = true
		}
	}
	for _, card := range board.Cards {
		if !grouped[card.ID] {
			itemsByColumn[card.ColumnID] = append(itemsByColumn[card.ColumnID], VoteEntry{Kind: VoteCard, ID: card.ID})
		}
	}
	if len(itemsByColumn) == 0 {
		return nil
	}
	if err := s.retros.StartVoting(ctx, teamID, retroID, 3); err != nil {
		return fmt.Errorf("start demo voting: %w", err)
	}
	var recipients []domain.ID
	recipientSeen := make(map[domain.ID]bool)
	for kudosIndex := range board.Kudos {
		kudos := &board.Kudos[kudosIndex]
		if !recipientSeen[kudos.RecipientMemberID] {
			recipientSeen[kudos.RecipientMemberID] = true
			recipients = append(recipients, kudos.RecipientMemberID)
		}
	}
	if len(members) >= 5 {
		demoVoteCounts := [...]int{5, 4, 3, 2, 1}
		for _, column := range board.Columns {
			if column.Kind != domain.ColumnRegular {
				continue
			}
			items := itemsByColumn[column.ID]
			for itemIndex, voteCount := range demoVoteCounts {
				if itemIndex >= len(items) {
					break
				}
				for voteIndex := 0; voteIndex < voteCount; voteIndex++ {
					member := members[(itemIndex*3+voteIndex)%len(members)]
					if err := s.retros.SeedDemoVote(ctx, teamID, retroID, member.ID, items[itemIndex], true); err != nil {
						return fmt.Errorf("cast demo column vote: %w", err)
					}
				}
			}
		}
	} else {
		for memberIndex := range members {
			member := &members[memberIndex]
			if memberIndex >= 6 {
				break
			}
			for columnIndex, column := range board.Columns {
				if column.Kind != domain.ColumnRegular || (memberIndex+columnIndex)%2 != 0 {
					continue
				}
				items := itemsByColumn[column.ID]
				if len(items) == 0 {
					continue
				}
				entry := items[(memberIndex+columnIndex)%len(items)]
				if err := s.retros.SeedDemoVote(ctx, teamID, retroID, member.ID, entry, true); err != nil {
					return fmt.Errorf("cast demo column vote: %w", err)
				}
			}
		}
	}
	for memberIndex := range members {
		member := &members[memberIndex]
		if memberIndex >= 6 {
			break
		}
		if len(recipients) > 0 && memberIndex%2 == 0 {
			for offset := range recipients {
				recipient := recipients[(memberIndex+offset)%len(recipients)]
				if recipient == member.ID {
					continue
				}
				if err := s.retros.SeedDemoVote(ctx, teamID, retroID, member.ID, VoteEntry{Kind: VoteRecipient, ID: recipient}, true); err != nil {
					return fmt.Errorf("cast demo kudos vote: %w", err)
				}
				break
			}
		}
		if memberIndex < 2 {
			if err := s.retros.SetVotingDone(ctx, teamID, retroID, member.ID, true); err != nil {
				return fmt.Errorf("mark demo voter done: %w", err)
			}
		}
	}
	if finish {
		if err := s.retros.FinishVoting(ctx, teamID, retroID); err != nil {
			return fmt.Errorf("finish demo voting: %w", err)
		}
		discussionBoard, boardErr := s.retros.Board(ctx, teamID, retroID)
		if boardErr != nil {
			return fmt.Errorf("load discussion demo board: %w", boardErr)
		}
		reactionKinds := []KudosReactionKind{KudosReactionClap, KudosReactionHeart, KudosReactionFire, KudosReactionLaugh}
		for memberIndex := range members {
			member := &members[memberIndex]
			for kudosIndex := range discussionBoard.Kudos {
				kudos := &discussionBoard.Kudos[kudosIndex]
				if (memberIndex*3+kudosIndex)%5 != 0 || member.ID == kudos.RecipientMemberID {
					continue
				}
				kind := reactionKinds[(memberIndex+kudosIndex)%len(reactionKinds)]
				if _, err := s.retros.ChangeKudosReaction(ctx, PersonalKey{}, teamID, retroID, member.ID, kudos.ID, kind, true); err != nil {
					return fmt.Errorf("seed discussion kudos reaction: %w", err)
				}
			}
		}
		if len(members) > 0 {
			for index, item := range []struct {
				body          string
				responsibleID domain.ID
			}{
				{body: localizedDemoText(language, "Обновить критерии готовности перед следующим релизом", "Update the acceptance criteria before the next release"), responsibleID: members[1%len(members)].ID},
				{body: localizedDemoText(language, "Добавить короткую проверку восстановления после выкладки", "Add a short recovery check after deployment")},
				{body: localizedDemoText(language, "Обсудить новый формат дежурств на планировании", "Discuss a new on-call rotation during planning"), responsibleID: members[2%len(members)].ID},
			} {
				actionItem, err := s.retros.AddActionItem(ctx, teamID, retroID, item.body, item.responsibleID)
				if err != nil {
					return fmt.Errorf("seed discussion action item: %w", err)
				}
				if index == 0 {
					if err := s.retros.SetActionItemCompleted(ctx, teamID, actionItem.ID, true); err != nil {
						return fmt.Errorf("complete demo action item: %w", err)
					}
				}
			}
		}
	}
	return nil
}

func (s DemoTeamService) seedGrouping(ctx context.Context, teamID, retroID, columnID domain.ID, language string) error {
	board, err := s.retros.Board(ctx, teamID, retroID)
	if err != nil {
		return fmt.Errorf("load cards for grouping demo: %w", err)
	}
	cards := make([]domain.Card, 0, len(board.Cards))
	for _, card := range board.Cards {
		if card.ColumnID == columnID {
			cards = append(cards, card)
		}
	}
	russianTitles := [...]string{"Надёжная поставка", "Рост команды", "Полезные улучшения"}
	englishTitles := [...]string{"Reliable delivery", "Team growth", "Helpful improvements"}
	titles := russianTitles[:]
	if language == "en" {
		titles = englishTitles[:]
	}
	groupIndex := 0
	for index := 0; index+1 < len(cards) && index < 6; index += 2 {
		if err := s.retros.Group(ctx, teamID, retroID,
			GroupingEntry{Kind: GroupingCard, ID: cards[index].ID},
			GroupingEntry{Kind: GroupingCard, ID: cards[index+1].ID},
		); err != nil {
			return fmt.Errorf("create demo group: %w", err)
		}
		groupedBoard, err := s.retros.Board(ctx, teamID, retroID)
		if err != nil {
			return fmt.Errorf("find demo group for title: %w", err)
		}
		var groupID domain.ID
		for _, theme := range groupedBoard.Themes {
			for _, card := range theme.Cards {
				if card.ID == cards[index].ID {
					groupID = theme.ID
					break
				}
			}
		}
		if groupID == "" {
			return ErrNotFound
		}
		if err := s.retros.UpdateGroupTitle(ctx, teamID, retroID, groupID, titles[groupIndex%len(titles)]); err != nil {
			return fmt.Errorf("name demo group: %w", err)
		}
		groupIndex++
	}
	return nil
}

func (s DemoTeamService) seedPastRetro(ctx context.Context, retroID domain.ID, columns []domain.RetroColumn, kudosColumn domain.ID, members []Member, random *mathrand.Rand, cardTexts, kudosTexts []string) (map[domain.ID]string, error) {
	stableOrder := make(map[domain.ID]string)
	for columnIndex, column := range columns {
		order := random.Perm(len(members))
		count := min(10, len(order))
		columnTexts := cardTexts
		if len(columns) > 1 {
			start := columnIndex * len(cardTexts) / len(columns)
			end := (columnIndex + 1) * len(cardTexts) / len(columns)
			columnTexts = cardTexts[start:end]
		}
		for textIndex, memberIndex := range order[:count] {
			member := members[memberIndex]
			body := columnTexts[textIndex%len(columnTexts)]
			card, err := s.retros.AddCard(ctx, PersonalKey{}, member.ID, retroID, column.ID, body)
			if err != nil {
				return nil, fmt.Errorf("add card in column %s: %w", column.ID, err)
			}
			stableOrder[card.ID] = "card|" + body
		}
	}
	if err := s.seedPastKudos(ctx, retroID, kudosColumn, members, random, stableOrder, kudosTexts); err != nil {
		return nil, err
	}
	return stableOrder, nil
}

func (s DemoTeamService) seedPastKudos(ctx context.Context, retroID, kudosColumn domain.ID, members []Member, random *mathrand.Rand, stableOrder map[domain.ID]string, kudosTexts []string) error {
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
				message := kudosTexts[textIndex%len(kudosTexts)]
				kudos, err := s.retros.AddKudos(ctx, PersonalKey{}, sender.ID, retroID, kudosColumn, recipient.ID, message)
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

func (s DemoTeamService) seedCurrentRetro(ctx context.Context, retroID domain.ID, columns []domain.RetroColumn, kudosColumn domain.ID, members []Member, random *mathrand.Rand, cardTexts, kudosTexts []string) error {
	activeOrder := random.Perm(len(members))
	activeCount := min(6, len(activeOrder))
	active := make([]Member, activeCount)
	for index, memberIndex := range activeOrder[:activeCount] {
		active[index] = members[memberIndex]
	}
	if activeCount == 0 {
		return nil
	}
	columnTextIndexes := make([]int, len(columns))
	for index := range active {
		member := &active[index]
		columnIndex := index % len(columns)
		column := columns[columnIndex]
		columnTexts := cardTexts
		if len(columns) > 1 {
			perColumn := len(cardTexts) / len(columns)
			start := columnIndex * perColumn
			end := start + perColumn
			if columnIndex == len(columns)-1 {
				end = len(cardTexts)
			}
			columnTexts = cardTexts[start:end]
		}
		cardCount := 1
		if index == 1 {
			cardCount = MaxCardsPerMemberPerColumn
		}
		if index >= 4 {
			cardCount = 0
		}
		for count := 0; count < cardCount; count++ {
			if _, err := s.retros.AddCard(ctx, PersonalKey{}, member.ID, retroID, column.ID, columnTexts[columnTextIndexes[columnIndex]%len(columnTexts)]); err != nil {
				return fmt.Errorf("add current card: %w", err)
			}
			columnTextIndexes[columnIndex]++
		}
	}
	if activeCount == 1 {
		return nil
	}
	first := &active[0]
	kudosCount := min(MaxKudosPerMember, activeCount-1)
	for index := 1; index <= kudosCount; index++ {
		recipient := active[index%activeCount]
		if _, err := s.retros.AddKudos(ctx, PersonalKey{}, first.ID, retroID, kudosColumn, recipient.ID, kudosTexts[index%len(kudosTexts)]); err != nil {
			return fmt.Errorf("add current kudos: %w", err)
		}
	}
	for index := 1; index < activeCount; index++ {
		sender, recipient := &active[index], first
		if _, err := s.retros.AddKudos(ctx, PersonalKey{}, sender.ID, retroID, kudosColumn, recipient.ID, kudosTexts[(index+3)%len(kudosTexts)]); err != nil {
			return fmt.Errorf("add current kudos: %w", err)
		}
	}
	return nil
}

func localizedDemoText(language, russian, english string) string {
	if language == "en" {
		return english
	}
	return russian
}

const demoRandomSeed int64 = 241208
