package redact

import (
	"fmt"
	"regexp"
	"strings"
)

const maxRevealLen = 200

var (
	numberPattern     = regexp.MustCompile(`^-?(\d+(\.\d*)?([eE][-+]?\d+)?|INF|NAN)$`)
	quotedPattern     = regexp.MustCompile(`'(?:[^'\\]|\\.)*'`)
	arrayKeyValue     = regexp.MustCompile(`'((?:[^'\\]|\\.)*)'(\s*=>\s*)('(?:[^'\\]|\\.)*'|-?\d+(?:\.\d+)?)`)
	objectPropValue   = regexp.MustCompile(`\$([A-Za-z_][A-Za-z0-9_]*)(\s*=\s*)('(?:[^'\\]|\\.)*'|-?\d+(?:\.\d+)?)`)
	bearerPattern     = regexp.MustCompile(`(?i)(bearer\s+)[^\s',\]}]+`)
	apiKeyPattern     = regexp.MustCompile(`\b(sk|pk|rk)_(live|test)_[A-Za-z0-9]+`)
	jwtPattern        = regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`)
	urlCredentials    = regexp.MustCompile(`(://)[^/\s:@']+:[^@\s']+@`)
	emailPattern      = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	identifierPattern = regexp.MustCompile(`[A-Za-z0-9]{10,}`)
	resourcePattern   = regexp.MustCompile(`^resource\(\d+\) of type \(([^)]*)\)`)
)

var sensitiveKeyParts = []string{
	"password", "passwd", "secret", "token", "authorization", "apikey", "api_key", "api-key",
	"cookie", "session", "credential", "private", "rfid", "iban", "cvv", "signature", "salt",
	"dsn", "database_url",
}

var sensitiveKeyWords = map[string]bool{"pin": true, "pan": true, "card": true, "auth": true, "pwd": true}

const redacted = "[REDACTED]"

func Mask(v string) string {
	s := strings.TrimSpace(v)
	switch {
	case s == "":
		return ""
	case s == "NULL" || s == "TRUE" || s == "FALSE" || s == "...":
		return s
	case numberPattern.MatchString(s):
		return s
	case strings.HasPrefix(s, "'"):
		return fmt.Sprintf("string(%d)", stringLen(s))
	case strings.HasPrefix(s, "["):
		if n, ok := countTopLevel(s); ok {
			return fmt.Sprintf("array(%d)", n)
		}
		return "array"
	case strings.HasPrefix(s, "class "):
		if f := strings.Fields(s); len(f) >= 2 {
			return "object(" + f[1] + ")"
		}
		return "object"
	case strings.HasPrefix(s, "enum("):
		if end := strings.Index(s, ")"); end != -1 {
			return s[:end+1]
		}
		return "enum"
	case strings.HasPrefix(s, "resource("):
		if m := resourcePattern.FindStringSubmatch(s); m != nil {
			return "resource(" + m[1] + ")"
		}
		return "resource"
	default:
		return "masked"
	}
}

func Reveal(v string) string {
	out := arrayKeyValue.ReplaceAllStringFunc(v, func(m string) string {
		sub := arrayKeyValue.FindStringSubmatch(m)
		if !sensitiveKey(sub[1]) {
			return m
		}
		return "'" + sub[1] + "'" + sub[2] + "'" + redacted + "'"
	})
	out = objectPropValue.ReplaceAllStringFunc(out, func(m string) string {
		sub := objectPropValue.FindStringSubmatch(m)
		if !sensitiveKey(sub[1]) {
			return m
		}
		return "$" + sub[1] + sub[2] + "'" + redacted + "'"
	})
	out = bearerPattern.ReplaceAllString(out, "${1}"+redacted)
	out = apiKeyPattern.ReplaceAllString(out, redacted)
	out = jwtPattern.ReplaceAllString(out, redacted)
	out = urlCredentials.ReplaceAllString(out, "${1}"+redacted+"@")
	out = emailPattern.ReplaceAllString(out, redacted)
	out = quotedPattern.ReplaceAllStringFunc(out, redactIdentifiers)
	if len(out) > maxRevealLen {
		out = out[:maxRevealLen] + "..."
	}
	return out
}

func Text(s string) string {
	out := bearerPattern.ReplaceAllString(s, "${1}"+redacted)
	out = apiKeyPattern.ReplaceAllString(out, redacted)
	out = jwtPattern.ReplaceAllString(out, redacted)
	out = urlCredentials.ReplaceAllString(out, "${1}"+redacted+"@")
	out = emailPattern.ReplaceAllString(out, redacted)
	return redactIdentifiers(out)
}

func URI(u string) string {
	if u == "" {
		return ""
	}
	path, query, hasQuery := strings.Cut(u, "?")
	path = redactIdentifiers(path)
	if !hasQuery {
		return path
	}
	params := strings.Split(query, "&")
	for i, p := range params {
		key, value, ok := strings.Cut(p, "=")
		if !ok || value == "" || numberPattern.MatchString(value) {
			continue
		}
		params[i] = key + "=[masked]"
	}
	return path + "?" + strings.Join(params, "&")
}

func redactIdentifiers(s string) string {
	return identifierPattern.ReplaceAllStringFunc(s, func(tok string) string {
		letters, digits := 0, 0
		for _, c := range tok {
			if c >= '0' && c <= '9' {
				digits++
			} else {
				letters++
			}
		}
		if letters >= 2 && digits >= 2 {
			return redacted
		}
		return tok
	})
}

func sensitiveKey(key string) bool {
	k := strings.ToLower(key)
	for _, part := range sensitiveKeyParts {
		if strings.Contains(k, part) {
			return true
		}
	}
	for _, word := range strings.FieldsFunc(k, func(r rune) bool { return !(r >= 'a' && r <= 'z') }) {
		if sensitiveKeyWords[word] {
			return true
		}
	}
	return false
}

func stringLen(s string) int {
	if len(s) < 2 {
		return 0
	}
	body := s[1:]
	if strings.HasSuffix(body, "'") {
		body = body[:len(body)-1]
	}
	n := 0
	for i := 0; i < len(body); i++ {
		if body[i] == '\\' && i+1 < len(body) {
			i++
		}
		n++
	}
	return n
}

func countTopLevel(s string) (int, bool) {
	if !strings.HasSuffix(s, "]") {
		return 0, false
	}
	body := strings.TrimSpace(s[1 : len(s)-1])
	if body == "" {
		return 0, true
	}
	depth, count := 0, 1
	inQuote := false
	start := 0
	for i := 0; i < len(body); i++ {
		c := body[i]
		if inQuote {
			if c == '\\' {
				i++
			} else if c == '\'' {
				inQuote = false
			}
			continue
		}
		switch c {
		case '\'':
			inQuote = true
		case '[', '{', '(':
			depth++
		case ']', '}', ')':
			depth--
		case ',':
			if depth == 0 {
				if strings.TrimSpace(body[start:i]) == "..." {
					return 0, false
				}
				count++
				start = i + 1
			}
		}
	}
	if strings.TrimSpace(body[start:]) == "..." {
		return 0, false
	}
	return count, true
}
