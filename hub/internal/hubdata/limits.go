package hubdata

import (
	"strings"
	"unicode/utf8"
)

const (
	MaxTitleRunes       = 120
	MaxDescriptionRunes = 2000
)

func CleanText(raw string, most int) string {
	text := strings.TrimSpace(raw)
	if utf8.RuneCountInString(text) <= most {
		return text
	}
	return strings.TrimSpace(string([]rune(text)[:most]))
}
