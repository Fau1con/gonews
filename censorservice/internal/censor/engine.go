package censor

import (
	"strings"
)

type Engine struct {
	words []string
}

func NewEngine(words []string) *Engine {
	normalized := make([]string, 0, len(words))
	for _, w := range words {
		w = strings.TrimSpace(strings.ToLower(w))
		if w != "" {
			normalized = append(normalized, w)
		}
	}
	return &Engine{words: normalized}
}

// Check Проверяет текст на наличие запрещенных слов и цензурирует их.
func (e *Engine) Check(text string) (approved bool, reason string, filtered string, matches []string) {
	if text == "" || len(e.words) == 0 {
		return true, "", text, nil
	}
	filtered = text
	lower := strings.ToLower(text)
	seen := map[string]struct{}{}
	for _, w := range e.words {
		if w == "" {
			continue
		}
		if !strings.Contains(lower, w) {
			continue
		}
		if _, ok := seen[w]; !ok {
			seen[w] = struct{}{}
			matches = append(matches, w)
		}
		filtered = replaceAllCaseInsensitive(filtered, w, strings.Repeat("*", len(w)))
		lower = strings.ToLower(filtered)
	}
	if len(matches) == 0 {
		return true, "", filtered, nil
	}
	return false, "contains banned words", filtered, matches
}

// replaceAllCaseInsensitive Заменяет все вхождения подстроки в строке без учета регистра.
func replaceAllCaseInsensitive(s, substr, repl string) string {
	if substr == "" {
		return s
	}
	ls := strings.ToLower(s)
	lsub := strings.ToLower(substr)
	var b strings.Builder
	for {
		i := strings.Index(ls, lsub)
		if i < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:i])
		b.WriteString(repl)
		next := i + len(substr)
		s = s[next:]
		ls = ls[next:]
	}
	return b.String()
}
