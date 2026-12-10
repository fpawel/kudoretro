package app

import (
	"testing"

	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
)

func TestAnonymityKeysAreScopedToPersonalKeyAndMembership(t *testing.T) {
	t.Parallel()
	first := PersonalKey{1}
	second := PersonalKey{2}
	retroID := domain.ID("retro")
	memberID := domain.ID("member")
	otherMemberID := domain.ID("other-member")

	assert.NotEqual(t, entryOwnerTag(first, retroID, memberID, "entry"), entryOwnerTag(second, retroID, memberID, "entry"))
	assert.NotEqual(t, quotaOwnerKey(first, retroID, memberID), quotaOwnerKey(second, retroID, memberID))
	assert.NotEqual(t, kudosPairKey(first, retroID, memberID, otherMemberID), kudosPairKey(second, retroID, memberID, otherMemberID))
	assert.NotEqual(t, voteKey(first, retroID, memberID), voteKey(second, retroID, memberID))
	assert.NotEqual(t, entryOwnerTag(first, retroID, memberID, "entry"), entryOwnerTag(first, retroID, otherMemberID, "entry"))
	assert.NotEqual(t, voteKey(first, retroID, memberID), voteKey(first, retroID, otherMemberID))
}
