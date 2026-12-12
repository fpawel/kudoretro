package web

import (
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
)

func canManageTeam(member *app.Member) bool {
	return member.IsAdmin
}

func canFacilitate(member *app.Member, retro *domain.Retrospective) bool {
	return canManageTeam(member) || retro.FacilitatorMemberID == member.ID
}

func canModerateEntries(member *app.Member, retro *domain.Retrospective) bool {
	if !canFacilitate(member, retro) {
		return false
	}
	switch retro.Phase {
	case domain.PhaseGrouping, domain.PhaseVoting, domain.PhaseDiscussion, domain.PhaseResults:
		return true
	default:
		return false
	}
}
