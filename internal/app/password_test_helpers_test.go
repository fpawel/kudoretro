package app

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

type testPasswordHasher struct{}

func (testPasswordHasher) Hash(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate test password salt: %w", err)
	}
	sum := testPasswordDigest(salt, password)
	return "test-sha256$" + hex.EncodeToString(salt) + "$" + hex.EncodeToString(sum[:]), nil
}

func (testPasswordHasher) Verify(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 3 || parts[0] != "test-sha256" {
		return false
	}
	salt, err := hex.DecodeString(parts[1])
	if err != nil || len(salt) != 16 {
		return false
	}
	want, err := hex.DecodeString(parts[2])
	if err != nil || len(want) != sha256.Size {
		return false
	}
	sum := testPasswordDigest(salt, password)
	return hmac.Equal(sum[:], want)
}

func testPasswordDigest(salt []byte, password string) [sha256.Size]byte {
	input := make([]byte, len(salt)+len(password))
	copy(input, salt)
	copy(input[len(salt):], password)
	return sha256.Sum256(input)
}

func newTestTeamService(repository TeamRepository) TeamService {
	return NewTeamService(repository, testPasswordHasher{})
}
