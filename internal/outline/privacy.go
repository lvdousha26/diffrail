package outline

import (
	"path"
	"regexp"
	"strings"
)

var credentialName = regexp.MustCompile(
	`(?:^|[._-])(?:credentials?|secrets?|tokens?|service[._-]?account|api[._-]?keys?|private[._-]?key|passwords?|kubeconfig)(?:[._-]|$)`)

// SensitivePath excludes likely credential stores from AI review. Callers
// check both repository-relative names of a rename, including deleted files.
func SensitivePath(name string) bool {
	name = strings.ToLower(strings.ReplaceAll(name, `\`, "/"))
	for part := range strings.SplitSeq(name, "/") {
		part = strings.TrimRight(part, " .")
		switch part {
		case ".env", ".envrc", ".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker",
			".npmrc", ".yarnrc", ".yarnrc.yml", ".pypirc", ".netrc", "_netrc",
			".git-credentials", ".gitconfig", ".htpasswd", ".vault-token",
			"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "id_ecdsa_sk", "id_ed25519_sk",
			"credentials", ".credentials", "secrets", ".secrets", "secret", ".secret",
			"auth.json", "kubeconfig", "terraform.tfstate.backup":
			return true
		}
		if strings.HasPrefix(part, ".env.") {
			return true
		}
	}
	file := strings.TrimRight(path.Base(name), " .")
	switch path.Ext(file) {
	case ".pem", ".key", ".p8", ".p12", ".pfx", ".ppk", ".jks", ".keystore",
		".crt", ".cer", ".cert", ".der", ".kdbx", ".tfstate", ".env":
		return true
	case "", ".json", ".xml", ".yaml", ".yml", ".toml", ".ini", ".properties", ".txt", ".conf", ".csv":
		return credentialName.MatchString(file)
	}
	return false
}

const (
	redacted = "[REDACTED]"
	keyType  = `(?:[A-Z0-9 -]+ )?PRIVATE KEY(?: BLOCK)?-----`
)

var (
	privateBlock = regexp.MustCompile(`(?s)-----BEGIN ` + keyType + `.*?(?:-----END ` + keyType + `|\z)`)
	orphanEnd    = regexp.MustCompile(`(?s)^.*-----END ` + keyType)
	encodedLine  = regexp.MustCompile(`(?m)^((?:(?:[+-]\d*|L\d+ ) *)?[ \t]*…?)[A-Za-z0-9+/]{60,}={0,2}\r?$`)
	userInfo     = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/\s?"']+@`)
	authHeader   = regexp.MustCompile(`(?i)(\b(?:bearer|authorization["']?[ \t]*:[ \t]*["']?basic)[ \t]+)[\w.~+/=-]+`)
	prefixedKey  = regexp.MustCompile(
		`\b(?:sk-|[rs]k_(?:live|test)_|gh[pousr]_|github_pat_|glpat-|xox[baprs]-|npm_|AIza|AKIA|ASIA)[\w-]{12,}` +
			`|\beyJ[\w-]+\.[\w-]+\.[\w-]+`)
	assignment = regexp.MustCompile(
		`(?i)(\b(?:[\w.-]+[._-])?(?:api[._-]?key|(?:access|secret|private)[._-]?key(?:[._-]?id)?|` +
			`(?:access|refresh|auth|api|session|id)?[._-]?token|(?:client|api)?[._-]?secret|password|passwd|passphrase|pwd)` +
			`["']?[ \t]*(?::=|=>|:|=)[ \t]*)` +
			`(?:"(?:\\.|[^"\\\r\n])*"?|'(?:\\.|[^'\\\r\n])*'?|\x60[^\x60\r\n]*\x60?|[^\s="'\x60>\[]\S*)`)
	envLookup = regexp.MustCompile(
		`^(?:process\.env\.\w+|os\.environ\[["']\w+["']\]|(?:os\.Getenv|getenv)\(["']\w+["']\)|\$\{\w+\})[,;]?$`)
)

// Redact masks common literal credentials in bounded excerpts. Sampling can
// split a value from its name or delimiters, so this is a best-effort filter.
func Redact(text string) string {
	if strings.Contains(text, "PRIVATE KEY") {
		text = privateBlock.ReplaceAllLiteralString(text, redacted)
		text = orphanEnd.ReplaceAllLiteralString(text, redacted)
	}
	text = encodedLine.ReplaceAllString(text, "$1"+redacted)
	text = userInfo.ReplaceAllString(text, "$1"+redacted+"@")
	text = authHeader.ReplaceAllString(text, "$1"+redacted)
	text = prefixedKey.ReplaceAllLiteralString(text, redacted)
	return assignment.ReplaceAllStringFunc(text, func(match string) string {
		prefix := assignment.FindStringSubmatch(match)[1]
		value := match[len(prefix):]
		// Preserve simple lookups, but not expressions with inline defaults.
		if envLookup.MatchString(value) {
			return match
		}
		return prefix + redacted
	})
}

// Keep a placeholder per affected record even if a key crosses a block
// boundary. Do this before filtering by scope so a nested request cannot
// accidentally expose the middle of a key. Ordinary text is redacted later.
func maskPrivate(text string, private *bool) string {
	if strings.Contains(text, "PRIVATE KEY") {
		start, end := privateBlock.MatchString(text), orphanEnd.MatchString(text)
		if start || end {
			*private = start && !end
			return Redact(text)
		}
	}
	if *private {
		return redacted
	}
	return text
}

// A field name, token prefix or value can straddle two adjacent records.
// Match across that boundary before sampling or emitting the next piece.
// Keep unrelated code after a closing quote intact. When a value reaches the
// end of a second piece, mask further fragments of the same physical line.
func redactContinuation(previous, text string) (string, bool) {
	pair, cut := previous+text, len(previous)
	for _, pattern := range []*regexp.Regexp{assignment, authHeader, prefixedKey} {
		for _, m := range pattern.FindAllStringSubmatchIndex(pair, -1) {
			if m[0] >= cut || m[1] <= cut {
				continue
			}
			if pattern == assignment && envLookup.MatchString(pair[m[3]:m[1]]) {
				continue
			}
			prefix := cut
			if len(m) > 2 {
				prefix = max(prefix, m[3])
			}
			return pair[cut:prefix] + redacted + pair[m[1]:], m[1] == len(pair)
		}
	}
	return text, false
}
