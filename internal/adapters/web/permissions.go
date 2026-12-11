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
