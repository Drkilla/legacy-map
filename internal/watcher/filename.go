package watcher

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/drkilla/legacy-map/internal/redact"
)

var xdebugTriggerParam = regexp.MustCompile(`^XDEBUG_(TRACE|TRIGGER|SESSION|SESSION_START|PROFILE)=`)

var runIDPattern = regexp.MustCompile(`lm-[0-9a-f]{16}`)

func NewRunID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("lm-%016x", time.Now().UnixNano())
	}
	return "lm-" + hex.EncodeToString(b)
}

func RunIDFromFilename(path string) string {
	return runIDPattern.FindString(filepath.Base(path))
}

type requestPart struct {
	path  []string
	query []string
}

func traceBaseName(path string) string {
	base := filepath.Base(path)
	base = strings.TrimSuffix(base, ".gz")
	return strings.TrimSuffix(base, ".xt")
}

func joinXdebugSegments(segs []string) []string {
	out := make([]string, 0, len(segs))
	for i := 0; i < len(segs); i++ {
		if segs[i] == "XDEBUG" && i+2 < len(segs) && segs[i+1] == "SESSION" && strings.HasPrefix(segs[i+2], "START=") {
			out = append(out, "XDEBUG_SESSION_"+segs[i+2])
			i += 2
			continue
		}
		if segs[i] == "XDEBUG" && i+1 < len(segs) && xdebugTriggerParam.MatchString("XDEBUG_"+segs[i+1]) {
			out = append(out, "XDEBUG_"+segs[i+1])
			i++
			continue
		}
		out = append(out, segs[i])
	}
	return out
}

func splitRequestPart(base string) (requestPart, bool) {
	var raw string
	for _, part := range strings.Split(base, ".") {
		if strings.HasPrefix(part, "_") {
			raw = part
			break
		}
	}
	if raw == "" {
		return requestPart{}, false
	}
	var rp requestPart
	inQuery := false
	for _, seg := range joinXdebugSegments(strings.Split(raw[1:], "_")) {
		if !inQuery && strings.Contains(seg, "=") {
			inQuery = true
		}
		if !inQuery {
			rp.path = append(rp.path, seg)
			continue
		}
		if seg != "" {
			rp.query = append(rp.query, seg)
		}
	}
	return rp, true
}

func DetectURIFromFilename(path string) (method, uri string) {
	rp, ok := splitRequestPart(traceBaseName(path))
	if !ok {
		return "", ""
	}
	uri = "/" + strings.Join(rp.path, "/")
	var query []string
	for _, q := range rp.query {
		if !xdebugTriggerParam.MatchString(q) {
			query = append(query, q)
		}
	}
	if len(query) > 0 {
		uri += "?" + strings.Join(query, "&")
	}
	return "", uri
}

var uriSeparators = strings.NewReplacer("/", "_", "?", "_", "&", "_")

func MaskedName(path string) string {
	base := filepath.Base(path)
	parts := strings.Split(base, ".")
	for i, part := range parts {
		if strings.HasPrefix(part, "_") {
			_, uri := DetectURIFromFilename(base)
			parts[i] = uriSeparators.Replace(redact.URI(uri))
			return strings.Join(parts, ".")
		}
	}
	return base
}

func MaskedPath(path string) string {
	return filepath.Join(filepath.Dir(path), MaskedName(path))
}
