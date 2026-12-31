package affinity

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"strings"
)

var (
	codeExt      = regexp.MustCompile(`^(?:\.[cm]?[jt]sx?|\.(?:go|py|java|kt|rs|rb|swift|php|cs|c|cc|cpp|h|hpp|vue|svelte))$`)
	testFile     = regexp.MustCompile(`(?i:^test_|[._-](?:test|spec)s?$)|(?:Test|Spec)s?$`)
	lineNumber   = regexp.MustCompile(`^[+L-]\d+ `)
	declaration  = regexp.MustCompile(`\b(?:func\s+(?:\([^)]*\)\s*)?|(?:def|fn|fun|function)\s+\*?\s*)([a-zA-Z_]\w*)`)
	arrow        = regexp.MustCompile(`\b(?:const|let|var)\s+(\w+)\s*=\s*(?:async\s*)?(?:function\b|\([^)]*\)\s*=>|\w+\s*=>)`)
	method       = regexp.MustCompile(`^(?:(?:public|private|protected|static|override|async|final|synchronized|abstract)\s+)*(?:[\w.<>\[\],?*]+\s+)?(\w+)\s*\([^();]*\)\s*(?::\s*\w+\s*)?\{`)
	call         = regexp.MustCompile(`\b([a-zA-Z_]\w*)\s*\(`)
	identifier   = regexp.MustCompile(`\b[a-zA-Z_]\w{8,63}\b`)
	importPrefix = regexp.MustCompile(`\b(?:from|import|require)\s*\(?\s*$`)
	pythonImport = regexp.MustCompile(`^from\s+(\.+)([\w.]*)\s+import\s+(\w+)`)
	routePrefix  = regexp.MustCompile(`(?i)\b(?:(?:get|post|patch|put|delete|request)(?:mapping)?|fetch|handlefunc|handle|newrequest|route|endpoint)\s*\(\s*,?\s*$`)
	parameter    = regexp.MustCompile(`/(?:[:*][\w-]+|\$?\{[^/{}]+\}|<[^/<>]+>|\[\w+\])`)
)

type extractor struct {
	Signals
	dir string
	ext string
}

func (x *extractor) add(kind relation, name string, source bool) {
	if name == "" || len(name) > 256 || len(x.items) >= maxSignals {
		return
	}
	// Only routes, feature names and figures cross language boundaries. Copy
	// any retained regexp captures to avoid holding the original diff.
	if kind >= tests {
		name = x.ext + ":" + name
	} else {
		name = strings.Clone(name)
	}
	v := signal{key{kind, name}, source}
	if !slices.Contains(x.items, v) {
		x.items = append(x.items, v)
	}
}

// Extract accepts a full block (optional label with " @ " hunk context) or a
// sample whose lines carry +N, -N or LN prefixes. It never opens a file.
func Extract(file, header, evidence string) Signals {
	file = strings.ReplaceAll(file, "\\", "/")
	ext := CodeExt(file)
	if ext == "" {
		return Signals{}
	}
	x := extractor{dir: path.Dir(file), ext: ext}
	switch ext {
	case ".tsx", ".ts", ".mts", ".cts", ".mjs", ".cjs", ".jsx", ".vue", ".svelte":
		x.ext = ".js"
	case ".cc", ".cpp", ".hpp", ".h":
		x.ext = ".c"
	case ".kt":
		x.ext = ".java"
	}
	module := strings.TrimSuffix(file, path.Ext(file))
	x.add(imports, module, false)
	if path.Base(module) == "index" || path.Base(module) == "__init__" {
		x.add(imports, x.dir, false)
	}
	base := path.Base(module)
	stem := testFile.ReplaceAllString(base, "")
	if len(stem) >= 3 && stem != "index" {
		dir := path.Base(x.dir)
		x.add(tests, stem, stem != base || dir == "tests" || dir == "__tests__")
	}
	if _, context, ok := strings.Cut(header, " @ "); ok {
		header = context
	}
	if header != "" {
		x.line(header, new(string))
	}
	var newSide, oldSide string
	for line := range strings.SplitSeq(evidence, "\n") {
		side := &newSide
		if strings.HasPrefix(line, "-") {
			side = &oldSide
		}
		if marker := lineNumber.FindString(line); marker != "" {
			line = line[len(marker):]
		} else if strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-") {
			line = line[1:]
		}
		x.line(strings.TrimSpace(line), side)
		if len(x.items) == maxSignals {
			break
		}
	}
	// Preserve explicit code links before file metadata in a parent with
	// enough children to exhaust the signal limit in one or two rounds.
	slices.SortStableFunc(x.items, func(a, b signal) int {
		return cmp.Compare(b.kind, a.kind)
	})
	return x.Signals
}

// CodeExt identifies source types handled by both grouping and segmentation.
func CodeExt(file string) string {
	ext := strings.ToLower(path.Ext(file))
	if codeExt.MatchString(ext) {
		return ext
	}
	return ""
}

// Definition returns the declared function name, if any. In particular, a
// condition such as "if verifyToken() {" is a call, not a Go method.
func Definition(ext, code string) string {
	if !strings.Contains(code, "(") && !strings.Contains(code, "=>") {
		return ""
	}
	for _, re := range []*regexp.Regexp{declaration, arrow, method} {
		if re == method && (ext == ".go" || ext == ".py" || ext == ".rs") {
			continue
		}
		if m := re.FindStringSubmatch(code); m != nil {
			if re == method {
				switch m[1] {
				case "if", "for", "switch", "catch", "while", "match":
					return ""
				}
			}
			return m[1]
		}
	}
	return ""
}

func (x *extractor) line(text string, end *string) {
	code := x.strip(text, end)
	defined := Definition(x.ext, code)
	if defined != "" || strings.Contains(code, "(") {
		if useful(defined) {
			x.add(calls, defined, false)
		}
		for _, m := range call.FindAllStringSubmatch(code, maxSignals) {
			if m[1] != defined && useful(m[1]) {
				x.add(calls, m[1], true)
			}
		}
	}
	if x.ext == ".py" {
		if m := pythonImport.FindStringSubmatch(code); m != nil {
			name := m[2]
			if name == "" {
				name = m[3]
			}
			x.add(imports, path.Join(x.dir, strings.Repeat("../", len(m[1])-1), strings.ReplaceAll(name, ".", "/")), true)
		}
	}
	// Keep only distinctive compound identifiers, not prose or repeated calls.
	if strings.ContainsAny(code, "=:.;[]{}") {
		for _, pos := range identifier.FindAllStringIndex(code, maxSignals) {
			name := code[pos[0]:pos[1]]
			compound := strings.Contains(name, "_") || strings.ToLower(name) != name && strings.ToUpper(name) != name
			if compound && name != defined && useful(name) && !strings.HasPrefix(strings.TrimSpace(code[pos[1]:]), "(") {
				x.add(feature, name, false)
			}
		}
	}
}

func useful(name string) bool {
	if len(name) < 3 || len(name) > 64 {
		return false
	}
	switch strings.ToLower(name) {
	case "get", "set", "put", "new", "add", "log", "len", "cap", "map", "run", "use", "end", "for", "int",
		"main", "init", "open", "close", "build", "setup", "start", "stop", "load", "save", "read", "write",
		"print", "println", "printf", "error", "errorf", "debug", "info", "warn", "panic", "fatal", "append",
		"make", "delete", "filter", "reduce", "push", "join", "split", "sort", "trim", "replace", "slice",
		"foreach", "tostring", "string", "parse", "keys", "values", "entries", "resolve", "reject", "then",
		"catch", "promise", "require", "import", "export", "return", "func", "function", "while", "switch",
		"match", "assert", "expect", "test", "describe", "render", "handle", "handler", "constructor", "request",
		"response", "context", "process", "execute", "callback", "addeventlistener", "removeeventlistener",
		"preventdefault", "queryselector", "queryselectorall", "createelement", "useeffect", "usestate", "usememo", "usecallback",
		"isloading", "classname", "innerhtml", "textcontent", "errormessage", "contenttype", "statuscode",
		"background", "withcancel", "withtimeout", "servehttp", "marshaljson", "unmarshaljson":
		return false
	}
	return true
}

// Strip quoted strings and comments before recognizing code. Track multiline
// comments separately for changed old/new lines, which may be interleaved.
func (x *extractor) strip(line string, end *string) string {
	var code strings.Builder
	for len(line) > 0 {
		if *end != "" {
			_, rest, ok := strings.Cut(line, *end)
			if !ok {
				break
			}
			*end, line = "", rest
			continue
		}
		i := strings.IndexAny(line, "/#'\"`")
		if i < 0 {
			if code.Len() == 0 {
				return line
			}
			code.WriteString(line)
			break
		}
		code.WriteString(line[:i])
		line = line[i:]
		if strings.HasPrefix(line, "//") || line[0] == '#' && (x.ext != ".c" || !strings.HasPrefix(line, "#include")) {
			break
		}
		if strings.HasPrefix(line, "/*") {
			*end, line = "*/", line[2:]
		} else if line[0] == '/' || line[0] == '#' {
			code.WriteByte(line[0])
			line = line[1:]
			continue
		} else if x.ext == ".py" && (strings.HasPrefix(line, "\"\"\"") || strings.HasPrefix(line, "'''")) {
			*end, line = line[:3], line[3:]
		} else {
			j := 1
			for j < len(line) && line[j] != line[0] {
				if line[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(line) {
				if line[0] == '`' {
					*end = "`"
				}
				break
			}
			x.literal(code.String(), line[1:j])
			line = line[j+1:]
		}
		code.WriteByte(' ')
	}
	return code.String()
}

func (x *extractor) literal(prefix, value string) {
	if len(value) > 256 {
		return
	}
	// Keep successive literals on the same line linear in total input size.
	prefix = prefix[max(0, len(prefix)-80):]
	include := x.ext == ".c" && strings.TrimSpace(prefix) == "#include" && !path.IsAbs(value)
	relative := strings.HasPrefix(value, "./") || strings.HasPrefix(value, "../")
	if include || relative && importPrefix.MatchString(prefix) {
		if ext := path.Ext(value); codeExt.MatchString(ext) {
			value = strings.TrimSuffix(value, ext)
		}
		x.add(imports, path.Join(x.dir, value), true)
		return
	}
	if _, suffix, ok := strings.Cut(value, " /"); ok {
		value = "/" + suffix // Go ServeMux method prefix
	}
	if strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "//") && routePrefix.MatchString(prefix) {
		value, _, _ = strings.Cut(value, "?")
		value = strings.TrimRight(parameter.ReplaceAllString(value, "/:"), "/")
		if len(value) >= 4 {
			x.add(route, value, false)
		}
	}
}
