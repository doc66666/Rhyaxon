// Package redact filters text crossing tool, history and model boundaries.
// Pattern matching is defense in depth. It cannot determine whether arbitrary
// opaque data is safe to share or replace the caller's grant checks.
package redact

import (
	"regexp"
	"strings"
)

const (
	privateKey = `-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|\z)`
	service    = `\b(?:sk-[a-z0-9_-]{12,}|gh[pousr]_[a-z0-9]{20,}|github_pat_[a-z0-9_]{20,}|glpat-[a-z0-9_-]{12,}|xox[baprs]-[a-z0-9-]{12,}|AIza[a-z0-9_-]{30,}|(?:AKIA|ASIA)[A-Z0-9]{16}\b|(?:sk|rk)_(?:live|test)_[a-z0-9]{12,}|eyJ[a-z0-9_-]{8,}\.[a-z0-9_-]{8,}\.[a-z0-9_-]{8,})`
	field      = `(?:\b|_)(?:api[._-]?key|passwd|password|(?:access|refresh|auth|id|session|bot)[._-]?token|token|(?:client[._-]?)?secret|secret[._-]?access[._-]?key|private[._-]?key)["']?\s*[:=]\s*`
	header     = `\b(?:bearer|basic)\s+[a-z0-9._~+/=-]{12,}`
	userinfo   = `\b[a-z][a-z0-9+.-]*://[^/\s:@]+:[^/\s@"']+@`
	// Capture the assignment prefix. A quoted value can contain spaces or
	// escaped characters. Retain its quotes so a JSON document remains valid.
	value = `"(?:[^"\\\r\n]|\\.){8,}"|'[^'\r\n]{8,}'|[a-z0-9/+_.!~%#@=-]{8,}`
)

var Credential = regexp.MustCompile(`(?i)` + privateKey + "|" + service + "|" + header + "|" + userinfo + "|(" + field + ")(" + value + ")")

const mask = "[已隐藏凭据]"

func Text(s string) string {
	return Credential.ReplaceAllStringFunc(s, func(match string) string {
		fields := Credential.FindStringSubmatch(match)
		if len(fields) < 3 || fields[1] == "" {
			return mask
		}
		value := fields[2]
		if value[0] == '"' || value[0] == '\'' {
			return fields[1] + value[:1] + mask + value[:1]
		}
		if strings.Contains(fields[1], `"`) {
			return fields[1] + `"` + mask + `"`
		}
		return fields[1] + mask
	})
}
