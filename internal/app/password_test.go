package app

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPasswordHasherVerifiesHashesUsingStoredIterationCount(t *testing.T) {
	t.Parallel()
	productionHasher := NewPasswordHasher()
	productionHash, err := productionHasher.Hash("correct horse battery staple")
	require.NoError(t, err, "hash password with production iteration count")
	assert.True(t, strings.HasPrefix(productionHash, "pbkdf2-sha256$600000$"), "production hash should use 600,000 iterations")

	testHash, err := NewTestPasswordHasher().Hash("correct horse battery staple")
	require.NoError(t, err, "hash password with test iteration count")
	assert.True(t, strings.HasPrefix(testHash, "pbkdf2-sha256$1$"), "test hash should use one iteration")

	assert.True(t, productionHasher.Verify(testHash, "correct horse battery staple"), "production verifier should read the stored test iteration count")
	assert.True(t, productionHasher.Verify(productionHash, "correct horse battery staple"), "production verifier should read the stored production iteration count")
	assert.False(t, productionHasher.Verify(testHash, "wrong password"), "wrong password should be rejected")
}
