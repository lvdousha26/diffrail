package provider

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func envelope(content, finish string) string {
	return fmt.Sprintf(`{"usage":{"prompt_tokens":71,"completion_tokens":42,"total_tokens":113},"choices":[{"finish_reason":%q,"message":{"role":"assistant","content":%q}}]}`, finish, content)
}

func (op operation) decodeResponse(data []byte, n int) (Result, error) {
	return op.decodeModel(data, n, false)
}

func TestValidGroups(t *testing.T) {
	for _, parts := range [][][]int{
		{{1}}, {{1}, {2}}, {{3, 1}, {2}}, {{1}, {2}, {3}}, {{11, 6, 3}, {2, 7, 1}, {4, 8, 12}, {5, 9, 10}},
	} {
		var groups []Group
		n := 0
		for _, ids := range parts {
			groups = append(groups, Group{Title: "Update handler", Impact: "Requests can fail fast.", IDs: ids})
			n += len(ids)
		}
		raw, err := json.Marshal(map[string][]Group{"groups": groups})
		if err != nil {
			t.Fatal(err)
		}
		data := envelope(string(raw), "stop")
		withoutUsage := strings.Replace(data, `"usage":{"prompt_tokens":71,"completion_tokens":42,"total_tokens":113},`, "", 1)
		result, err := overview.decodeResponse([]byte(withoutUsage), n)
		if err != nil || result.Usage != nil || !reflect.DeepEqual(result.Groups, groups) {
			t.Fatalf("result %+v, err %v", result, err)
		}
	}
}

func TestInvalidGroupsKeepUsage(t *testing.T) {
	const one = `{"groups":[{"title":"Update handler","impact":"Requests fail fast.","ids":[1]}]}`
	for name, bad := range map[string]string{
		"not JSON":        "private reply",
		"trailing object": one + "{}",
		"extra field":     strings.Replace(one, `"ids"`, `"path":"x","ids"`, 1),
		"inner usage":     strings.Replace(one, `"groups"`, `"usage":{},"groups"`, 1),
		"empty title":     strings.Replace(one, "Update handler", "   ", 1),
		"multi-line":      strings.Replace(one, "Update handler", `A\nB`, 1),
		"bidi":            strings.Replace(one, "Update handler", `abc\u202e`, 1),
		"missing impact":  strings.Replace(one, `"impact":"Requests fail fast.",`, "", 1),
		"title length":    strings.Replace(one, "Update handler", strings.Repeat("长", 97), 1),
		"impact length":   strings.Replace(one, "Requests fail fast.", strings.Repeat("a", 221), 1),
		"no groups":       `{"groups":[]}`,
		"empty group":     strings.Replace(one, "[1]", "[]", 1),
		"duplicate":       strings.Replace(one, "[1]", "[1,1]", 1),
		"out of range":    strings.Replace(one, "[1]", "[2]", 1),
		"ambiguous id":    strings.Replace(one, "[1]", `["1,2"]`, 1),
		"duplicate key":   strings.Replace(one, `"ids"`, `"ids":[2],"ids"`, 1),
		"wrong case":      strings.Replace(one, `"ids"`, `"IDs"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			checkFailure(t, envelope(bad, "stop"), errGroups)
		})
	}
	for _, finish := range []string{"", "length", "content_filter", "tool_calls"} {
		checkFailure(t, envelope(one, finish), errResponse)
	}
	for _, content := range []string{"", "   "} {
		checkFailure(t, envelope(content, "stop"), errResponse)
	}
	for _, extra := range []string{`"refusal":"private reply"`, `"tool_calls":[{}]`} {
		checkFailure(t, strings.Replace(envelope(one, "stop"), `"role"`, extra+`,"role"`, 1), errResponse)
	}
	for _, bad := range []string{`{"choices":[]}`, `{"error":"private reply"}`, "<html>private reply</html>"} {
		if got, err := overview.decodeResponse([]byte(bad), 1); err != errResponse || got.Groups != nil || got.Usage != nil {
			t.Fatal("malformed response accepted")
		}
	}
}

func checkFailure(t *testing.T, data string, want error) {
	t.Helper()
	got, err := overview.decodeResponse([]byte(data), 1)
	if err != want || got.Groups != nil || got.Usage == nil || got.Usage.Total != 113 {
		t.Fatalf("invalid reply should yield %v with usage, got %v, result %+v", want, err, got)
	}
}

func TestCoverageRules(t *testing.T) {
	for _, parts := range [][][]int{
		{{1, 2, 3, 4, 5}}, {{1}, {2}, {3}, {4}, {5}}, {{1}, {2}, {3, 4}},
		{{1, 2}, {2, 3, 4, 5}}, {{1, 2, 3, 4, 5}, {}}, {{1, 2}, {0, 4, 5}}, {{1, 2}, {3, 4, 6}},
	} {
		var groups []Group
		for _, ids := range parts {
			groups = append(groups, Group{Title: "a", Impact: "b", IDs: ids})
		}
		if ValidPartition(groups, 5) {
			t.Errorf("accepted invalid partitions %v", parts)
		}
	}
}

func TestCachedSummaryValidation(t *testing.T) {
	groups := testGroups([]int{1, 3}, []int{2})
	if !ValidPartition(groups, 3) || ValidPartition(nil, 0) || ValidPartition(groups, MaxItems+1) {
		t.Fatal("incorrect cached partition bounds")
	}
	for _, text := range []string{"", " ", " a", "a\nline", "\xff", "a\u202e"} {
		groups[0].Title = text
		if ValidText("t", text) || ValidPartition(groups, 3) || groups[0].Title != text {
			t.Fatalf("unexpected validation or mutation of %q", text)
		}
	}
}

func TestUsage(t *testing.T) {
	for _, u := range []*tokenUsage{nil, {}, {Prompt: -1}, {Completion: -1}, {Total: -1}, {Total: 1_000_000_001}} {
		if u.usage() != nil {
			t.Error("invalid usage should be unknown")
		}
	}
	if got := (&tokenUsage{Prompt: 71, Completion: 42}).usage(); got == nil || got.Total != 113 {
		t.Fatal("missing total")
	}
}
