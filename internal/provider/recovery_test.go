package provider

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestSmartBoundsAndCoverage(t *testing.T) {
	c := mustClient(t, "http://127.0.0.1", "")
	items := batchItems(MaxSmartItems)
	items[0].Label += " [calls #256]"
	ids := make([]int, len(items))
	for i := range ids {
		ids[i] = i + 1
	}
	content := []byte(groupReply(t, ids[:128], ids[128:]))
	for _, op := range []operation{smart, blocks, overview, merge, tree} {
		body, err := c.requestBody(op, "en", items)
		got, decodeErr := op.decodeResponse(content, len(items))
		if op != smart {
			if err != errInput || decodeErr != errGroups || got.Partial != nil {
				t.Errorf("oversized ordinary operation %d", op)
			}
			continue
		}
		var req struct {
			Max int `json:"max_tokens"`
		}
		if err != nil || json.Unmarshal(body, &req) != nil || req.Max != longReplyLimit ||
			!strings.Contains(string(body), "SMART.") || !strings.Contains(string(body), "hints in labels") ||
			decodeErr != nil || len(got.Groups) != 2 || got.Groups[1].IDs[127] != MaxSmartItems {
			t.Fatalf("invalid smart input or reply: %v %v", err, decodeErr)
		}
	}
	if _, err := c.requestBody(smart, "zh", batchItems(MaxSmartItems+1)); err != errInput {
		t.Fatal("accepted an oversized smart input")
	}
	ids[0] = MaxSmartItems
	if _, err := smart.decodeResponse([]byte(groupReply(t, ids[:128], ids[128:])), len(items)); err != errGroups {
		t.Fatal("accepted smart reply with duplicated or omitted ID")
	}
	items[0].ID = MaxSmartItems
	if _, err := c.requestBody(smart, "zh", items); err != errInput {
		t.Fatal("accepted smart input with duplicated or omitted ID")
	}
}

func TestSmartWindowAppliesToBatchesAndMerges(t *testing.T) {
	base := mustClient(t, "http://127.0.0.1", "")
	small := base.WithWindow(8192)
	items := batchItems(MaxItems)
	for i := range items {
		items[i].Label = strings.Repeat("𠜎", 96)
		items[i].Evidence = strings.Repeat("𠜎", 220)
	}
	for _, op := range []operation{smart, tree, blocks, merge} {
		if _, err := small.requestBody(op, "zh", items); err != ErrWindow {
			t.Errorf("operation %d let a long prompt through: %v", op, err)
		}
		if _, err := base.requestBody(op, "zh", items); err != nil {
			t.Errorf("window leaked into original session: %v", err)
		}
	}
}

func TestSmartRetryDoesNotGuessAmbiguousMembership(t *testing.T) {
	data := []byte(groupReply(t, []int{1, 2}, []int{3, 4}, []int{4, 5}, []int{6, 9}))
	got, err := smart.decodeResponse(data, 6)
	if err != errGroups || len(got.Groups) != 0 || len(got.Partial) != 1 || !reflect.DeepEqual(got.Partial[0].IDs, []int{1, 2}) {
		t.Fatalf("ambiguous partial partition: %+v (%v)", got, err)
	}
}

func TestNormalizeModelIDs(t *testing.T) {
	const content = `{"groups":[{"title":" A ","impact":"a","ids":["1",2]},{"title":"B","impact":"b","ids":3},{"title":"C","impact":"c","ids":"4"}]}`
	for _, text := range []string{content, "```json\n" + content + "\n```", "\n```JSON\r\n" + content + "\r\n```\n", "```\n" + content + "\n```"} {
		got, err := overview.decodeResponse([]byte(envelope(text, "stop")), 4)
		want := []Group{{Title: "A", Impact: "a", IDs: []int{1, 2}}, {Title: "B", Impact: "b", IDs: []int{3}}, {Title: "C", Impact: "c", IDs: []int{4}}}
		if err != nil || !reflect.DeepEqual(got.Groups, want) || got.Partial != nil || got.Usage == nil || got.Usage.Total != 113 {
			t.Fatalf("unambiguous IDs should survive: %+v %v", got, err)
		}
	}
	const one = `{"groups":[{"title":"A","impact":"a","ids":[1]}]}`
	for _, ids := range []string{`"01"`, `"+1"`, `" 1"`, `"1 "`, `"1e0"`, `"1.0"`, `1.0`, `1e0`, `"1,2"`, `"1x"`, `"999999999999999999999"`, `null`, `true`, `[1,"1"]`, `[[1]]`, `["1",null]`} {
		checkFailure(t, envelope(strings.Replace(one, "[1]", ids, 1), "stop"), errGroups)
	}
	for _, bad := range []string{"```js\n" + one + "\n```", "reply:\n```json\n" + one + "\n```", "```json\n" + one + "\n```\nmore"} {
		checkFailure(t, envelope(bad, "stop"), errGroups)
	}
	var cached Group
	if json.Unmarshal([]byte(`{"title":"A","impact":"a","ids":["1"]}`), &cached) == nil {
		t.Fatal("model repair must not affect cached data")
	}
}

func TestPartialLeavesKeepOnlyUnambiguousIDs(t *testing.T) {
	const content = `{"groups":[
		{"title":" B ","impact":"b","ids":"2"},
		{"title":"A","impact":"a","ids":[1]},
		{"title":"C","impact":"c","ids":[3]},
		{"title":"C2","impact":"c2","ids":["3"]},
		{"title":"D","impact":"d","ids":[4]},
		{"title":"DE","impact":"de","ids":[4,5]},
		{"title":"F","impact":"f","ids":[]},
		{"title":"G","impact":"g","ids":[0]},
		{"title":"H","impact":"h","ids":[13]},
		{"title":"I","impact":"bad\ntext","ids":[9]},
		{"title":"J","ids":[10]},
		{"title":"K","impact":"k","ids":11},
		{"title":"L","impact":false,"ids":12},
		{"title":"G","impact":"g","ids":[7,null]},
		null
	]}`
	for _, op := range []operation{blocks, tree, overview, merge} {
		got, err := op.decodeResponse([]byte(envelope(content, "stop")), 12)
		var want []Group
		if op == blocks || op == tree {
			want = []Group{{Title: "A", Impact: "a", IDs: []int{1}}, {Title: "B", Impact: "b", IDs: []int{2}}, {Title: "K", Impact: "k", IDs: []int{11}}}
		}
		if err != errGroups || got.Groups != nil || got.Topics != nil || got.Usage == nil || got.Usage.Total != 113 || !reflect.DeepEqual(got.Partial, want) {
			t.Errorf("operation %d invalid recovery: %+v %v", op, got, err)
		}
	}
}

func TestPartialTreeWithoutParents(t *testing.T) {
	leaves := testGroups([]int{1}, []int{2}, []int{3}, []int{4}, []int{5})
	groups, err := json.Marshal(leaves)
	if err != nil {
		t.Fatal(err)
	}
	for _, topics := range []string{"", `,"topics":null`, `,"topics":{}`, `,"topics":[{"ids":[1,2,3,4,5],"title":"all","impact":"all"}]`} {
		content := fmt.Sprintf(`{"groups":%s%s}`, groups, topics)
		got, err := tree.decodeResponse([]byte(envelope(content, "stop")), 5)
		if err != errGroups || got.Groups != nil || got.Topics != nil || !reflect.DeepEqual(got.Partial, leaves) {
			t.Errorf("bad parents must not discard valid leaves: %+v %v", got, err)
		}
		data, err := json.Marshal(got)
		if err != nil || strings.Contains(string(data), leaves[0].Title) {
			t.Error("partial results must stay internal")
		}
	}
}

func TestPartialLeavesRejectKeyAndMalformedResponse(t *testing.T) {
	key := rand.Text()
	leaves := testGroups([]int{1}, []int{2})
	leaves[0].Title = "Bearer " + key
	response := modelReply(t, map[string][]Group{"groups": leaves})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, response)
	}))
	defer server.Close()
	got, err := mustClient(t, server.URL, key).SummarizeBlocks(t.Context(), "en", batchItems(3))
	if err != errResponse || got.Partial != nil || got.Groups != nil || got.Usage == nil || got.Usage.Total != 113 {
		t.Fatal("echoed key must invalidate the whole batch without losing usage")
	}
	const content = `{"groups":[{"title":"A","impact":"a","ids":[1]}]}`
	for _, bad := range []string{envelope(content, "length"), envelope(content+"{}", "stop"),
		envelope(strings.Replace(content, `"groups":`, `"groups":[],"groups":`, 1), "stop"),
		envelope(strings.Replace(content, `"groups":`, `"usage":{},"groups":`, 1), "stop")} {
		got, err = blocks.decodeResponse([]byte(bad), 3)
		if err == nil || got.Partial != nil || got.Groups != nil {
			t.Fatal("ambiguous response exposed leaves")
		}
	}
}
