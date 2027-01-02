package app

import (
	"context"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type retroTimerTestRepository struct {
	RetroRepository
	board      domain.RetroBoard
	startPhase domain.RetroPhase
	startTheme domain.ID
	startEnd   int64
	pausedAt   int64
	resumedAt  int64
	addedAt    int64
	stopped    bool
}

func (r *retroTimerTestRepository) GetRetroBoard(context.Context, domain.ID, domain.ID) (domain.RetroBoard, error) {
	return r.board, nil
}

func (r *retroTimerTestRepository) StartRetroTimer(_ context.Context, _, _, _ domain.ID, phase domain.RetroPhase, themeID domain.ID, endAt int64) error {
	r.startPhase, r.startTheme, r.startEnd = phase, themeID, endAt
	r.board.Retro.Timer = domain.RetroTimer{Phase: phase, ThemeID: themeID, EndAtMillis: endAt}
	return nil
}

func (r *retroTimerTestRepository) PauseRetroTimer(_ context.Context, _, _, _ domain.ID, now int64) error {
	r.pausedAt = now
	r.board.Retro.Timer = domain.RetroTimer{Phase: r.board.Retro.Phase, ThemeID: r.board.Retro.Timer.ThemeID, RemainingMillis: r.board.Retro.Timer.EndAtMillis - now}
	return nil
}

func (r *retroTimerTestRepository) ResumeRetroTimer(_ context.Context, _, _, _ domain.ID, now int64) error {
	r.resumedAt = now
	r.board.Retro.Timer.EndAtMillis = now + r.board.Retro.Timer.RemainingMillis
	r.board.Retro.Timer.RemainingMillis = 0
	return nil
}

func (r *retroTimerTestRepository) AddMinuteToRetroTimer(_ context.Context, _, _, _ domain.ID, now int64) error {
	r.addedAt = now
	if r.board.Retro.Timer.EndAtMillis > 0 {
		if r.board.Retro.Timer.EndAtMillis < now {
			r.board.Retro.Timer.EndAtMillis = now
		}
		r.board.Retro.Timer.EndAtMillis += int64(time.Minute / time.Millisecond)
	} else {
		r.board.Retro.Timer.RemainingMillis += int64(time.Minute / time.Millisecond)
	}
	return nil
}

func (r *retroTimerTestRepository) StopRetroTimer(context.Context, domain.ID, domain.ID, domain.ID) error {
	r.stopped = true
	r.board.Retro.Timer = domain.RetroTimer{}
	return nil
}

type retroTimerTestEvents struct{ published int }

func (e *retroTimerTestEvents) PublishBoardChanged(context.Context, domain.ID) { e.published++ }

func TestRetroServiceTimerLifecycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const teamID, retroID, facilitatorID, themeID = domain.ID("team"), domain.ID("retro"), domain.ID("facilitator"), domain.ID("theme")
	repository := &retroTimerTestRepository{board: domain.RetroBoard{
		Retro:  domain.Retrospective{ID: retroID, TeamID: teamID, Phase: domain.PhaseDiscussion, FacilitatorMemberID: facilitatorID},
		Themes: []domain.Theme{{ID: themeID}},
	}}
	events := &retroTimerTestEvents{}
	service := RetroService{repository: repository, publish: events.PublishBoardChanged}

	require.NoError(t, service.StartTimer(ctx, teamID, retroID, facilitatorID, themeID, 3*time.Minute))
	assert.Equal(t, domain.PhaseDiscussion, repository.startPhase)
	assert.Equal(t, themeID, repository.startTheme)
	assert.Greater(t, repository.startEnd, time.Now().UTC().UnixMilli())
	require.NoError(t, service.PauseTimer(ctx, teamID, retroID, facilitatorID))
	assert.Positive(t, repository.pausedAt)
	require.NoError(t, service.ResumeTimer(ctx, teamID, retroID, facilitatorID))
	assert.Positive(t, repository.resumedAt)
	require.NoError(t, service.AddTimerMinute(ctx, teamID, retroID, facilitatorID))
	assert.Positive(t, repository.addedAt)
	require.NoError(t, service.StopTimer(ctx, teamID, retroID, facilitatorID))
	assert.True(t, repository.stopped)
	assert.Equal(t, 5, events.published)
}

func TestRetroServiceTimerRestrictions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const teamID, retroID, facilitatorID, participantID, themeID = domain.ID("team"), domain.ID("retro"), domain.ID("facilitator"), domain.ID("participant"), domain.ID("theme")
	newService := func(phase domain.RetroPhase) (RetroService, *retroTimerTestRepository) {
		repository := &retroTimerTestRepository{board: domain.RetroBoard{
			Retro:  domain.Retrospective{ID: retroID, TeamID: teamID, Phase: phase, FacilitatorMemberID: facilitatorID},
			Themes: []domain.Theme{{ID: themeID}},
		}}
		return RetroService{repository: repository, publish: func(context.Context, domain.ID) {}}, repository
	}

	service, _ := newService(domain.PhaseCollect)
	require.ErrorIs(t, service.StartTimer(ctx, teamID, retroID, participantID, "", 3*time.Minute), ErrTimerForbidden)
	require.ErrorIs(t, service.StartTimer(ctx, teamID, retroID, facilitatorID, "", 4*time.Minute), ErrInvalidTimerDuration)

	for _, phase := range []domain.RetroPhase{domain.PhaseGrouping, domain.PhaseVoting, domain.PhaseResults} {
		t.Run(string(phase), func(t *testing.T) {
			t.Parallel()
			phaseService, _ := newService(phase)
			require.ErrorIs(t, phaseService.StartTimer(ctx, teamID, retroID, facilitatorID, themeID, 5*time.Minute), ErrTimerUnavailable)
		})
	}

	service, repository := newService(domain.PhaseCollect)
	require.NoError(t, service.StartTimer(ctx, teamID, retroID, facilitatorID, themeID, 5*time.Minute))
	assert.Empty(t, repository.startTheme, "collection timer is not bound to a theme")

	service, _ = newService(domain.PhaseDiscussion)
	require.ErrorIs(t, service.StartTimer(ctx, teamID, retroID, facilitatorID, "missing-theme", 5*time.Minute), ErrTimerUnavailable)
}

func TestRetroServiceDiscussionTimerCanReplaceTheme(t *testing.T) {
	t.Parallel()
	const teamID, retroID, facilitatorID, firstThemeID, secondThemeID = domain.ID("team"), domain.ID("retro"), domain.ID("facilitator"), domain.ID("first"), domain.ID("second")
	repository := &retroTimerTestRepository{board: domain.RetroBoard{
		Retro:  domain.Retrospective{ID: retroID, TeamID: teamID, Phase: domain.PhaseDiscussion, FacilitatorMemberID: facilitatorID},
		Themes: []domain.Theme{{ID: firstThemeID}, {ID: secondThemeID}},
	}}
	service := RetroService{repository: repository, publish: func(context.Context, domain.ID) {}}
	require.NoError(t, service.StartTimer(context.Background(), teamID, retroID, facilitatorID, firstThemeID, 3*time.Minute))
	require.NoError(t, service.StartTimer(context.Background(), teamID, retroID, facilitatorID, secondThemeID, 10*time.Minute))
	assert.Equal(t, secondThemeID, repository.startTheme)
}

func TestRetroServiceTimerActionsRequireFacilitator(t *testing.T) {
	t.Parallel()
	const teamID, retroID, facilitatorID, participantID = domain.ID("team"), domain.ID("retro"), domain.ID("facilitator"), domain.ID("participant")
	for _, test := range []struct {
		name   string
		action func(RetroService, domain.ID) error
	}{
		{name: "pause", action: func(service RetroService, memberID domain.ID) error {
			return service.PauseTimer(context.Background(), teamID, retroID, memberID)
		}},
		{name: "resume", action: func(service RetroService, memberID domain.ID) error {
			return service.ResumeTimer(context.Background(), teamID, retroID, memberID)
		}},
		{name: "add minute", action: func(service RetroService, memberID domain.ID) error {
			return service.AddTimerMinute(context.Background(), teamID, retroID, memberID)
		}},
		{name: "stop", action: func(service RetroService, memberID domain.ID) error {
			return service.StopTimer(context.Background(), teamID, retroID, memberID)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			repository := &retroTimerTestRepository{board: domain.RetroBoard{Retro: domain.Retrospective{
				ID: retroID, TeamID: teamID, Phase: domain.PhaseCollect, FacilitatorMemberID: facilitatorID,
				Timer: domain.RetroTimer{Phase: domain.PhaseCollect, EndAtMillis: time.Now().Add(time.Minute).UnixMilli()},
			}}}
			service := RetroService{repository: repository, publish: func(context.Context, domain.ID) {}}
			require.ErrorIs(t, test.action(service, participantID), ErrTimerForbidden)
		})
	}
	for _, phase := range []domain.RetroPhase{domain.PhaseGrouping, domain.PhaseVoting, domain.PhaseResults} {
		for _, test := range []struct {
			name   string
			action func(RetroService, domain.ID) error
		}{
			{name: "pause", action: func(service RetroService, memberID domain.ID) error {
				return service.PauseTimer(context.Background(), teamID, retroID, memberID)
			}},
			{name: "resume", action: func(service RetroService, memberID domain.ID) error {
				return service.ResumeTimer(context.Background(), teamID, retroID, memberID)
			}},
			{name: "add minute", action: func(service RetroService, memberID domain.ID) error {
				return service.AddTimerMinute(context.Background(), teamID, retroID, memberID)
			}},
			{name: "stop", action: func(service RetroService, memberID domain.ID) error {
				return service.StopTimer(context.Background(), teamID, retroID, memberID)
			}},
		} {
			t.Run(string(phase)+"/"+test.name, func(t *testing.T) {
				t.Parallel()
				repository := &retroTimerTestRepository{board: domain.RetroBoard{Retro: domain.Retrospective{
					ID: retroID, TeamID: teamID, Phase: phase, FacilitatorMemberID: facilitatorID,
				}}}
				service := RetroService{repository: repository, publish: func(context.Context, domain.ID) {}}
				require.ErrorIs(t, test.action(service, facilitatorID), ErrTimerUnavailable)
			})
		}
	}
}
