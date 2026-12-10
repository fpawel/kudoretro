package app

import (
	_ "embed"
	"strings"
)

var (
	// Список взят из SecLists Common-Credentials/10k-most-common.txt (лицензия MIT).
	//go:embed common_passwords.txt
	commonPasswords   string
	commonPasswordSet = func() map[string]struct{} {
		set := make(map[string]struct{}, 10_000)
		for _, password := range strings.Split(commonPasswords, "\n") {
			if password = strings.TrimSpace(password); password != "" {
				set[strings.ToLower(password)] = struct{}{}
			}
		}
		return set
	}()
)

func validatePassword(password string) error {
	if len([]rune(password)) < 12 || len(password) > 1024 {
		return ErrPasswordTooShort
	}
	if _, ok := commonPasswordSet[strings.ToLower(password)]; ok {
		return ErrCommonPassword
	}
	return nil
}
