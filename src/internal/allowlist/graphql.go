package allowlist

import (
	"strconv"
	"strings"
)

// isInlineGraphQLQuery recognizes a single query with no trailing definitions.
// It checks the operation boundary and leaves full query validation to GitHub.
func isInlineGraphQLQuery(text string) bool {
	text = skipGraphQLTrivia(text)
	if !strings.HasPrefix(text, "{") {
		end := graphQLNameEnd(text)
		if text[:end] != "query" {
			return false
		}
		text = skipGraphQLTrivia(text[end:])
		text = skipGraphQLTrivia(text[graphQLNameEnd(text):])
		if strings.HasPrefix(text, "(") {
			var ok bool
			text, ok = afterGraphQLGroup(text)
			if !ok {
				return false
			}
			text = skipGraphQLTrivia(text)
		}
	}
	if !strings.HasPrefix(text, "{") {
		return false
	}
	first := skipGraphQLTrivia(text[1:])
	if graphQLNameEnd(first) == 0 && !strings.HasPrefix(first, "...") {
		return false
	}
	rest, ok := afterGraphQLGroup(text)
	return ok && skipGraphQLTrivia(rest) == ""
}

func graphQLNameEnd(text string) int {
	for i, r := range text {
		if r != '_' && !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && !(i > 0 && r >= '0' && r <= '9') {
			return i
		}
	}
	return len(text)
}

func skipGraphQLTrivia(text string) string {
	for {
		text = strings.TrimLeft(text, " \t\r\n,\uFEFF")
		if !strings.HasPrefix(text, "#") {
			return text
		}
		end := strings.IndexAny(text, "\r\n")
		if end < 0 {
			return ""
		}
		text = text[end:]
	}
}

func afterGraphQLGroup(text string) (string, bool) {
	var closing []byte
	for len(text) > 0 {
		switch text[0] {
		case '(':
			closing = append(closing, ')')
		case '[':
			closing = append(closing, ']')
		case '{':
			closing = append(closing, '}')
		case ')', ']', '}':
			last := len(closing) - 1
			if last < 0 || text[0] != closing[last] {
				return "", false
			}
			if last == 0 {
				return text[1:], true
			}
			closing = closing[:last]
		case '#':
			text = skipGraphQLTrivia(text)
			continue
		case '"':
			if strings.HasPrefix(text, `"""`) {
				return "", false // Leave block strings on the conservative path.
			}
			quoted, err := strconv.QuotedPrefix(text)
			if err != nil {
				return "", false
			}
			text = text[len(quoted):]
			continue
		}
		text = text[1:]
	}
	return "", false
}
