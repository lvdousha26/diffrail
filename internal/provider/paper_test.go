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

func TestPaperPromptsAndEstimates(t *testing.T) {
	client := mustClient(t, "http://127.0.0.1", "")
	client.SetSource("paper")
	items := batchItems(7)
	items[0].Label += " [calls #3]"
	items[1].Label += " [figure #3, figure #7]"
	for _, lang := range []string{"zh", "en"} {
		for _, op := range []operation{overview, smart, blocks, tree, merge} {
			prompt, err := client.prepare(op, lang, items)
			if err != nil {
				t.Fatal(err)
			}
			for _, term := range []string{"claim", "method", "evidence", "limit", "links", "note", localize(lang)("图表编号", "figure/table")} {
				if !strings.Contains(prompt.system, term) {
					t.Errorf("operation %d omitted %q", op, term)
				}
			}
			for _, term := range []string{"Git", "permission", "权限", "calls and shared", "调用关系"} {
				if strings.Contains(prompt.system, term) {
					t.Errorf("paper operation %d included %q", op, term)
				}
			}
			if strings.Contains(prompt.system, "figure #N") != (op != blocks) {
				t.Errorf("wrong figure hint for operation %d", op)
			}
			if op == overview {
				continue
			}
			total, ok := 0, true
			if op == smart {
				total, ok = client.SmartEstimate(lang, items)
			} else {
				total, err = client.estimate(op, lang, items)
			}
			if !ok || err != nil || total <= prompt.inputTokens()+client.linkEstimate(op, len(items)) || total >= prompt.inputTokens()+client.replyLimit(op) {
				t.Errorf("unexpected paper estimate for %d: %d, %v", op, total, err)
			}
			tight := client.WithWindow(prompt.inputTokens() + client.replyLimit(op) - 1)
			if _, err := tight.requestBody(op, lang, items); err != ErrWindow {
				t.Errorf("operation %d did not reserve its entire reply", op)
			}
		}
		if strings.Contains(askInstructions("paper", lang), "Git") {
			t.Error("question did not use paper context")
		}
	}
	client.SetSource("document")
	if client.Paper() || client.linkEstimate(tree, 7) != 0 {
		t.Error("paper settings leaked into ordinary documents")
	}
}

func TestPaperSharedEvidenceAndStrictCoverage(t *testing.T) {
	groups := testGroups([]int{1, 2}, []int{3, 4, 5})
	source := Link{Role: "evidence", ID: 3, Note: "Table 2, test accuracy 91.2%"}
	groups[0].Links = []Link{{Role: "method", ID: 2, Note: "Random assignment"}, source}
	groups[1].Links = []Link{source}
	body := []byte(modelReply(t, map[string][]Group{"groups": groups}))
	for _, op := range []operation{overview, smart, merge} {
		got, err := op.decodeModel(body, 5, true)
		if err != nil || !reflect.DeepEqual(got.Groups, groups) || !ValidSmart(got.Groups, 5) || !ValidPartition(got.Groups, 5) {
			t.Errorf("operation %d lost shared evidence: %+v, %v", op, got, err)
		}
		if _, err := op.decodeModel(body, 5, false); err != errGroups {
			t.Error("accepted paper-only fields outside paper mode")
		}
	}
	groups[1].IDs = []int{2, 4, 5}
	invalid := []byte(modelReply(t, map[string][]Group{"groups": groups}))
	if _, err := smart.decodeModel(invalid, 5, true); err != errGroups {
		t.Fatal("reference incorrectly counted as primary coverage")
	}
}

func TestPaperInvalidLinksAreNotGuessed(t *testing.T) {
	const content = `{"groups":[{"title":"A","impact":"a","ids":[1],"links":[
		{"role":"method","id":1,"note":" Controls "},
		{"role":"method","id":1,"note":"Duplicate"},
		{"role":"method","id":1,"note":"Bad field","page":8},
		{"role":"limit","id":2,"id":1,"note":"Duplicate key"},
		{"role":"claim","id":0,"note":"Out of range"},
		{"role":"claim","id":2,"note":"Out of range"},
		{"role":"result","id":1,"note":"Unknown role"},
		{"role":"limit","id":1,"note":"multiline\ntext"},
		{"role":"limit","id":1,"note":"bidi\u202e"},
		{"role":"claim","id":1,"note":"LONG"},
		{"role":"claim","id":1,"note":" "},
		{"role":"limit","id":1,"note":"No replication"}
	]}]}`
	body := envelope(strings.Replace(content, "LONG", strings.Repeat("长", 97), 1), "stop")
	got, err := blocks.decodeModel([]byte(body), 1, true)
	want := []Link{{Role: "method", ID: 1, Note: "Controls"}, {Role: "limit", ID: 1, Note: "No replication"}}
	if err != nil || !reflect.DeepEqual(got.Groups[0].Links, want) {
		t.Fatalf("invalid links leaked or dropped valid siblings: %+v, %v", got, err)
	}
	groups := testGroups([]int{1, 2, 3}, []int{4, 5, 6, 7})
	for i := 1; i <= MaxLinks+1; i++ {
		groups[0].Links = append(groups[0].Links, Link{Role: "method", ID: i, Note: "Control"})
	}
	reply := []byte(modelReply(t, map[string][]Group{"groups": groups}))
	got, err = smart.decodeModel(reply, 7, true)
	if err != nil || len(got.Groups[0].Links) != MaxLinks || ValidSmart(groups, 7) {
		t.Fatal("model or cached link count was not bounded")
	}
	bad := groups[0].Links[:2]
	bad[1] = bad[0]
	groups[0].Links = bad
	if ValidPartition(groups, 7) {
		t.Fatal("duplicate cached citation accepted")
	}
	bad[1].ID = 8
	if ValidSmart(groups, 7) {
		t.Fatal("out-of-range cached citation accepted")
	}
}

func TestSmallPaperTreeAndPartialLeaves(t *testing.T) {
	leaves := testGroups([]int{1}, []int{2})
	self := Link{Role: "claim", ID: 1, Note: "Earlier stopping"}
	other := Link{Role: "evidence", ID: 2, Note: "Table 3"}
	leaves[0].Links = []Link{self, other}
	topics := testGroups([]int{1}, []int{2})
	topics[0].Links = []Link{self, other}
	response := modelReply(t, map[string][]Group{"groups": leaves, "topics": topics})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []struct{ Content string } }
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Messages) != 2 ||
			!strings.Contains(body.Messages[0].Content, "TREE.") || !strings.Contains(body.Messages[0].Content, "2–2") {
			t.Error("incorrect shape of short paper tree request")
		}
		fmt.Fprint(w, response)
	}))
	defer server.Close()
	client := mustClient(t, server.URL, "")
	client.SetSource("paper")
	for _, op := range []operation{tree, merge} {
		if _, err := client.estimate(op, "en", batchItems(1)); err != errInput {
			t.Errorf("operation %d tried to make a parent from one block", op)
		}
		for n := 2; n <= 4; n++ {
			if _, err := client.estimate(op, "en", batchItems(n)); err != nil {
				t.Errorf("operation %d rejected %d paper inputs: %v", op, n, err)
			}
		}
	}
	got, err := client.SummarizeTree(t.Context(), "en", batchItems(2))
	if err != nil || !reflect.DeepEqual(got.Topics, topics) || !reflect.DeepEqual(got.Groups[0].Links, []Link{self}) {
		t.Fatalf("wrong leaf ownership or shared topic: %+v, %v", got, err)
	}
	body := []byte(modelReply(t, map[string][]Group{"groups": leaves}))
	got, err = tree.decodeModel(body, 2, true)
	if err != nil || got.Topics != nil || len(got.Groups) != 2 {
		t.Errorf("short paper should retain complete leaves: %+v, %v", got, err)
	}
	got, err = tree.decodeModel(body, 5, true)
	if err != errGroups || len(got.Partial) != 2 || !reflect.DeepEqual(got.Partial[0].Links, []Link{self}) {
		t.Errorf("invalid partial leaf citations: %+v, %v", got, err)
	}
}

func TestPaperEchoedCredentialIsNotCached(t *testing.T) {
	key := rand.Text()
	groups := testGroups([]int{1})
	groups[0].Links = []Link{{Role: "claim", ID: 1, Note: key}}
	reply := modelReply(t, map[string][]Group{"groups": groups})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, reply)
	}))
	defer server.Close()
	client := mustClient(t, server.URL, key)
	client.SetSource("paper")
	for _, n := range []int{1, 2} {
		got, err := client.SummarizeBlocks(t.Context(), "en", batchItems(n))
		if err != errResponse || got.Partial != nil || got.Groups != nil || got.Usage == nil || got.Usage.Total != 113 {
			t.Error("credential could enter the summary cache")
		}
	}
}
