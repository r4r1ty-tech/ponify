// Package sanitize убирает секреты (query, userinfo) из URL в ошибках и логах.
package sanitize

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// URL возвращает безопасное представление URL без userinfo, query и fragment.
func URL(u *url.URL) string {
	if u == nil {
		return ""
	}
	c := *u
	c.User = nil
	c.RawQuery = ""
	c.ForceQuery = false
	c.Fragment = ""
	c.RawFragment = ""
	return c.String()
}

// URLString разбирает строку и возвращает безопасное представление; при ошибке прячет всё после ?/#.
func URLString(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err == nil && u.Scheme != "" {
		return URL(u)
	}
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		if at := strings.IndexByte(rest, '@'); at >= 0 {
			rest = rest[at+1:]
		}
		return raw[:i+3] + rest
	}
	return raw
}

// HTTPError переписывает *url.Error так, чтобы исходный URL с query/userinfo не попал в текст.
// Внутренняя причина сохраняется для errors.Is/As.
func HTTPError(u *url.URL, err error) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		inner := ue.Err
		if inner == nil {
			inner = errors.New("ошибка запроса")
		}
		// Если внутренняя ошибка сама содержит URL — чистим текстово, сохраняя Unwrap.
		msg := TextURLs(inner.Error())
		return &sanitizedError{msg: fmt.Sprintf("%s %s: %s", ue.Op, URL(u), msg), err: inner}
	}
	return &sanitizedError{msg: TextURLs(err.Error()), err: err}
}

type sanitizedError struct {
	msg string
	err error
}

func (e *sanitizedError) Error() string { return e.msg }
func (e *sanitizedError) Unwrap() error { return e.err }

var urlRE = regexp.MustCompile(`https?://[^\s"'<>]+`)

// TextURLs заменяет все http(s)-URL в тексте на безопасные (без query/userinfo).
func TextURLs(s string) string {
	return urlRE.ReplaceAllStringFunc(s, func(m string) string {
		trimmed := strings.TrimRight(m, ".,;:)")
		suffix := m[len(trimmed):]
		return URLString(trimmed) + suffix
	})
}
