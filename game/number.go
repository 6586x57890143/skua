package game

import (
	"strconv"
	"strings"
)

// Number reads a whole message as one integer, the way people type an
// answer: "740", "1,234", "1 234", "= 740". Anything else in the message
// means it was conversation, not an answer.
func Number(text string) (int64, bool) {
	s := strings.TrimSpace(text)
	if len(s) > 32 {
		return 0, false
	}
	s = strings.TrimSpace(strings.TrimPrefix(s, "="))
	sign := ""
	if rest, ok := strings.CutPrefix(s, "-"); ok {
		sign, s = "-", rest
	}
	// Separators count only where they group thousands, so "12, 15" and
	// "1 2 3" stay chat.
	for _, sep := range []string{",", " "} {
		parts := strings.Split(s, sep)
		if len(parts) == 1 {
			continue
		}
		if len(parts[0]) == 0 || len(parts[0]) > 3 {
			return 0, false
		}
		for _, p := range parts[1:] {
			if len(p) != 3 {
				return 0, false
			}
		}
		s = strings.Join(parts, "")
		break
	}
	if s == "" || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(sign+s, 10, 64)
	return n, err == nil
}
