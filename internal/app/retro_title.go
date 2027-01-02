package app

import (
	"fmt"
	"math/big"

	"github.com/fpawel/kudoretro/internal/domain"
)

func SuggestedRetroTitle(retros []domain.Retrospective, prefix string) string {
	used := make(map[string]struct{}, len(retros))
	var latest *domain.Retrospective
	for index := range retros {
		retro := &retros[index]
		used[retro.Title] = struct{}{}
		if index == 0 || retro.CreatedAt.After(latest.CreatedAt) {
			latest = retro
		}
	}
	if len(retros) == 0 {
		return fmt.Sprintf("%s 1", prefix)
	}

	if next, ok := incrementTitleSuffix(latest.Title); ok {
		if _, exists := used[next]; !exists {
			return next
		}
	}

	for number := len(retros) + 1; ; number++ {
		candidate := fmt.Sprintf("%s %d", prefix, number)
		if _, exists := used[candidate]; !exists {
			return candidate
		}
	}
}

func incrementTitleSuffix(title string) (string, bool) {
	start := len(title)
	for start > 0 && title[start-1] >= '0' && title[start-1] <= '9' {
		start--
	}
	if start == 0 || start == len(title) {
		return "", false
	}
	digits := title[start:]
	number, ok := new(big.Int).SetString(digits, 10)
	if !ok {
		return "", false
	}
	number.Add(number, big.NewInt(1))
	return title[:start] + fmt.Sprintf("%0*s", len(digits), number.String()), true
}
