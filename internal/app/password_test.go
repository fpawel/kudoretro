package app

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPasswordHasherVerifiesHashesUsingStoredIterationCount(t *testing.T) {
	t.Parallel()
	productionHasher := NewPBKDF2PasswordHasher()
	productionHash, err := productionHasher.Hash("correct horse battery staple")
	require.NoError(t, err, "hash password with production iteration count")
	assert.True(t, strings.HasPrefix(productionHash, "pbkdf2-sha256$600000$"), "production hash should use 600,000 iterations")

	salt := make([]byte, 16)
	_, err = rand.Read(salt)
	require.NoError(t, err, "generate salt for compatibility hash")
	key, err := pbkdf2.Key(sha256.New, "correct horse battery staple", salt, 1, 32)
	require.NoError(t, err, "derive compatibility hash")
	testHash := fmt.Sprintf("pbkdf2-sha256$1$%s$%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))

	assert.True(t, productionHasher.Verify(testHash, "correct horse battery staple"), "production verifier should read the stored test iteration count")
	assert.True(t, productionHasher.Verify(productionHash, "correct horse battery staple"), "production verifier should read the stored production iteration count")
	assert.False(t, productionHasher.Verify(testHash, "wrong password"), "wrong password should be rejected")

	keySalt := []byte("0123456789abcdef0123456789abcdef")
	personalKey, err := productionHasher.DerivePersonalKey("correct horse battery staple", keySalt)
	require.NoError(t, err)
	wantPersonalKey, err := pbkdf2.Key(sha256.New, "correct horse battery staple", keySalt, passwordIterations, 32)
	require.NoError(t, err)
	assert.Equal(t, wantPersonalKey, personalKey[:], "personal key should use the production PBKDF2 settings")
}

func TestNewPasswordAuthServiceRequiresMailer(t *testing.T) {
	t.Parallel()
	assert.PanicsWithValue(t, "app: password auth dependencies are required", func() {
		NewPasswordAuthService(nil, NewPBKDF2PasswordHasher(), nil, NewLoginRateLimiter(), time.Now)
	})
}

func TestMaskEmail(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "é***@example.com", MaskEmail("élise@example.com"))
	assert.Equal(t, "*@example.com", MaskEmail("é@example.com"))
	assert.Equal(t, "*@example.com", MaskEmail("a@example.com"))
	assert.Equal(t, "***", MaskEmail("@example.com"))
	assert.Equal(t, "***", MaskEmail("missing-domain"))
}
