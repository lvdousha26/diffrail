package unified

import (
	"cmp"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/lvdousha26/diffrail/internal/review"
)

var (
	errPath     = errors.New("invalid or unsafe patch path")
	errMismatch = errors.New("inconsistent file headers")
	indexLine   = regexp.MustCompile(`^index ([[:xdigit:]]{1,64})\.\.([[:xdigit:]]{1,64})(?: [0-7]{6})?$`)
	mode        = regexp.MustCompile(`^[0-7]{6}$`)
	score       = regexp.MustCompile(`^(?:dis)?similarity index (?:[0-9]{1,2}|100)%$`)
)

// Decode Git's C-style quoted names before checking for path components.
// Apply the same restrictions on every OS, even though names never touch disk.
func name(raw string) (string, error) {
	if len(raw) > 128<<10 {
		return "", errPath
	}
	if strings.HasPrefix(raw, `"`) {
		var err error
		raw, err = strconv.Unquote(raw)
		if err != nil {
			return "", errPath
		}
	}
	raw = strings.TrimPrefix(raw, "./")
	if !review.ValidStaticPath(raw) {
		return "", errPath
	}
	return raw, nil
}

func names(left, right string) (string, string, error) {
	decode := func(s string) (string, error) {
		if s == "/dev/null" {
			return "", nil
		}
		return name(s)
	}
	old, err := decode(left)
	if err != nil {
		return "", "", err
	}
	next, err := decode(right)
	if err != nil || old == "" && next == "" {
		return "", "", errPath
	}
	if (old == "" || strings.HasPrefix(old, "a/")) && (next == "" || strings.HasPrefix(next, "b/")) {
		old = strings.TrimPrefix(old, "a/")
		next = strings.TrimPrefix(next, "b/")
	}
	return old, next, nil
}

func fileNames(f *File, left, right string) error {
	// Only --- and +++ can carry a tab-separated timestamp.
	left, _, _ = strings.Cut(left, "\t")
	right, _, _ = strings.Cut(right, "\t")
	old, next, err := names(left, right)
	if err != nil {
		return err
	}
	path := cmp.Or(next, old)
	status := "M"
	switch {
	case old == "":
		status = "A"
	case next == "":
		status = "D"
	case old != next:
		status = "R"
	}
	if status != "R" {
		old = ""
	} else if f.Status == "C" {
		status = "C"
	}
	if f.Path != "" && (f.Path != path || f.OldPath != old || f.Status != "M" && f.Status != status) {
		return errMismatch
	}
	f.Status, f.Path, f.OldPath = status, path, old
	return nil
}

// Spaces do not cause Git to quote a name. Equal paths occupy two equal
// halves. A rename/copy supplies the exact left name in its own header.
func gitNames(raw, from string) (string, string, error) {
	split := (len(raw) - 1) / 2
	switch {
	case strings.HasPrefix(raw, `"`):
		prefix, err := strconv.QuotedPrefix(raw)
		if err != nil {
			return "", "", errPath
		}
		split = len(prefix)
	case from != "":
		split = len(from)
		if strings.HasPrefix(raw, "a/"+from+" ") {
			split += 2
		}
	}
	if split < 1 || split >= len(raw) || raw[split] != ' ' {
		return "", "", errPath
	}
	return raw[:split], raw[split+1:], nil
}

// A pure mode change, rename or copy preserves the blob. An addition or
// deletion without content can only refer to an empty blob. The index is
// optional (e.g. for in-memory comparisons), but must agree when present.
func metadataOnly(status, similarity, before, after string) bool {
	if similarity != "" && similarity != "similarity index 100%" {
		return false
	}
	if before == "" {
		return true
	}
	if status != "A" && status != "D" {
		return before == after
	}
	if status == "D" {
		before, after = after, before
	}
	// Git can abbreviate either empty blob ID to as few as four digits.
	const emptySHA1 = "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391"
	const emptySHA256 = "473a0f4c3be8a93681a267e3b1e9a7dcda1185436fe141f7749120a303721813"
	return strings.Trim(before, "0") == "" && len(after) >= 4 &&
		(strings.HasPrefix(emptySHA1, after) || strings.HasPrefix(emptySHA256, after))
}

func (p *parser) gitHeader(f *File) error {
	raw := p.take()[len("diff --git "):]
	f.Status = "M"
	var from, to, before, after, similarity string
	var modeChange bool
	for {
		line := p.peek()
		switch {
		case strings.HasPrefix(line, "index "):
			ids := indexLine.FindStringSubmatch(line)
			if before != "" || ids == nil {
				return p.bad("invalid index")
			}
			before, after = strings.ToLower(ids[1]), strings.ToLower(ids[2])
		case score.MatchString(line):
			if similarity != "" {
				return p.bad("duplicate similarity index")
			}
			similarity = line
		case strings.HasPrefix(line, "old mode "):
			if modeChange || f.Status != "M" || !mode.MatchString(line[len("old mode "):]) {
				return p.bad("invalid old mode")
			}
			p.take()
			value, ok := strings.CutPrefix(p.peek(), "new mode ")
			if !ok || !mode.MatchString(value) {
				return p.bad("invalid new mode")
			}
			modeChange = true
		case strings.HasPrefix(line, "new file mode "), strings.HasPrefix(line, "deleted file mode "):
			value, added := strings.CutPrefix(line, "new file mode ")
			if !added {
				value = strings.TrimPrefix(line, "deleted file mode ")
			}
			if modeChange || f.Status != "M" || !mode.MatchString(value) {
				return p.bad("invalid file mode")
			}
			f.Status = "D"
			if added {
				f.Status = "A"
			}
		case strings.HasPrefix(line, "rename from "), strings.HasPrefix(line, "copy from "):
			if f.Status != "M" {
				return p.bad("conflicting change type")
			}
			action, _, _ := strings.Cut(line, " ")
			var err error
			from, err = name(p.take()[len(action+" from "):])
			if err != nil {
				return p.bad(err.Error())
			}
			dest, ok := strings.CutPrefix(p.peek(), action+" to ")
			if !ok {
				return p.bad("missing destination")
			}
			to, err = name(dest)
			if err != nil || from == to {
				return p.bad(errPath.Error())
			}
			f.Status = "R"
			if action == "copy" {
				f.Status = "C"
			}
		default:
			left, right, err := gitNames(raw, from)
			if err != nil {
				return p.bad(err.Error())
			}
			old, next, err := names(left, right)
			if err != nil || old == "" || next == "" {
				return p.bad(errPath.Error())
			}
			if from == "" && old != next || from != "" && (old != from || next != to) {
				return p.bad(errMismatch.Error())
			}
			f.Path, f.OldPath = next, from
			switch {
			case strings.HasPrefix(line, "Binary files "):
				if f.Status == "A" {
					left = "/dev/null"
				}
				if f.Status == "D" {
					right = "/dev/null"
				}
				if p.take() != "Binary files "+left+" and "+right+" differ" {
					return p.bad("invalid binary header")
				}
				f.Binary = true
			case line == "GIT binary patch":
				f.Binary = true
				return p.binary()
			case !strings.HasPrefix(line, "--- "):
				if !modeChange && f.Status == "M" || !metadataOnly(f.Status, similarity, before, after) {
					return p.bad("incomplete file section")
				}
			}
			return nil
		}
		p.take()
	}
}

// Verify the envelope and base85 line structure only. Never decompress or
// execute a binary delta, and never allocate from the claimed literal size.
func (p *parser) binary() error {
	p.take()
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz!#$%&()*+-;<=>?@^_\x60{|}~"
	for block := 0; block < 2; block++ {
		kind, size, _ := strings.Cut(p.peek(), " ")
		if kind != "literal" && kind != "delta" {
			if block == 0 {
				return p.bad("missing binary block")
			}
			break
		}
		if _, err := strconv.ParseUint(size, 10, 64); err != nil {
			return p.bad("invalid binary size")
		}
		p.take()
		start := p.line
		for p.rest != "" && p.peek() != "" {
			line := p.take()
			n := strings.IndexByte("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz", line[0]) + 1
			if n == 0 || len(line) != 1+5*((n+3)/4) {
				return p.bad("invalid binary data")
			}
			for i := 1; i < len(line); i++ {
				if !strings.ContainsRune(alphabet, rune(line[i])) {
					return p.bad("invalid binary data")
				}
			}
		}
		if p.line == start {
			return p.bad("empty binary block")
		}
		p.blanks()
	}
	return nil
}
