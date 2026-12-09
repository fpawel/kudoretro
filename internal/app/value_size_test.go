package app_test

import (
	"testing"
	"unsafe"

	"github.com/fpawel/kudoretro/internal/adapters/sqlite"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/stretchr/testify/require"
)

func TestImmutableServicesAndRepositoriesFitByValue(t *testing.T) {
	t.Parallel()
	const maxValueSize = 80
	require.Less(t, unsafe.Sizeof(app.PBKDF2PasswordHasher{}), uintptr(maxValueSize))
	require.Less(t, unsafe.Sizeof(app.TeamService{}), uintptr(maxValueSize))
	require.Less(t, unsafe.Sizeof(app.RetroService{}), uintptr(maxValueSize))
	require.Less(t, unsafe.Sizeof(app.ProfileService{}), uintptr(maxValueSize))
	require.Less(t, unsafe.Sizeof(app.DemoTeamService{}), uintptr(maxValueSize))
	require.Less(t, unsafe.Sizeof(app.AvatarService{}), uintptr(maxValueSize))
	require.Less(t, unsafe.Sizeof(sqlite.TeamRepository{}), uintptr(maxValueSize))
	require.Less(t, unsafe.Sizeof(sqlite.RetroRepository{}), uintptr(maxValueSize))
}
