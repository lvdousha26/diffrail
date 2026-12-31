package affinity

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestVisibleRelationships(t *testing.T) {
	for _, tt := range []struct {
		file, header, body, peer, other, want string
	}{
		{"auth.go", "M auth.go @ func (s *Svc) ValidateOrder(id int) -32 +34", "-return false\n+return true", "cart.go", "+svc.ValidateOrder(cart.ID)", "calls"},
		{"auth.go", "", "func ValidateOrder(id int)\n-31 return old\n+32 return updated", "cart.go", "+42 svc.ValidateOrder(cart.ID)", "calls"},
		{"auth.go", "", "func ValidateOrder() bool", "cart.go", "+if ValidateOrder() {", "calls"},
		{"auth.go", "", "func Pay() error", "cart.go", "+Pay()", "calls"},
		{"cart.ts", "", "L2 export const hydrateBasket = async (id: number) => fetch(url)", "web.tsx", "L3 await hydrateBasket(42)", "calls"},
		{"cart.js", "", "export function hydrateBasket(id) {", "main.js", "hydrateBasket(1)", "calls"},
		{"cart.py", "", "async def hydrate_basket(user):", "routes.py", "await hydrate_basket(user)", "calls"},
		{"Cart.java", "", "public static void hydrateBasket(User u) {", "UI.java", "Cart.hydrateBasket(user);", "calls"},
		{"lib/cart/index.ts", "", "+export const cart = true", "src/cart.ts", "+import { cart } from '../lib/cart'", "imports"},
		{"lib/cart.js", "", "", "lib/ui.js", `+const cart = require("./cart.js")`, "imports"},
		{"lib/basket.py", "", "", "lib/ui/widgets.py", "+from ..basket import load", "imports"},
		{"lib/cart.h", "", "", "lib/shop.c", `+#include "./cart.h"`, "imports"},
		{"lib/cart.hpp", "", "", "lib/shop.cpp", `+#include "cart.hpp"`, "imports"},
		{"auth.go", "", "", "auth_test.go", "go test", "tests"},
		{"src/auth.ts", "", "", "tests/auth.spec.ts", "", "tests"},
		{"src/auth.py", "", "", "tests/test_auth.py", "", "tests"},
		{"Cart.java", "", "", "CartTest.java", "", "tests"},
		{"flags.ts", "", "+const enableOrderPreview = true", "settings.js", "+if (enableOrderPreview) {", "feature"},
		{"router.go", "", `+mux.HandleFunc("GET /orders/{id}", h)`, "client.ts", "+fetch(`/orders/${id}?debug=1`)", "route"},
	} {
		pair := []Signals{Extract(tt.peer, "", tt.other), Extract(tt.file, tt.header, tt.body)}
		if got := Hints(pair); !slices.Equal(got, []string{tt.want + " #2", ""}) {
			t.Errorf("%s -> %s: got %q, want %q; signals %+v", tt.peer, tt.file, got, tt.want, pair)
		}
	}
}

func TestFigureHintsUseOnlyInputIDs(t *testing.T) {
	items := []Signals{
		Figures([]string{"Fig. 2", "Fig. 2", "fig:private"}),
		Figures([]string{"Table 2"}),
		Figures([]string{"Fig. 2"}),
		Figures([]string{"fig:private"}),
	}
	if got := Hints(items); !slices.Equal(got, []string{"figure #3, figure #4", "", "", ""}) {
		t.Fatalf("unexpected links or leaked caption: %q", got)
	}
	if got := Order(items); !slices.Equal(got, []int{0, 2, 3, 1}) {
		t.Fatalf("unrelated table displaced a figure citation: %v", got)
	}
	if hint := Hints([]Signals{Union(items[1:]), items[0]})[0]; hint != "figure #2" {
		t.Fatalf("lost figure at merge: %q", hint)
	}
}

func TestNoSpuriousLinks(t *testing.T) {
	items := []Signals{
		Extract("auth.go", "", "+func ValidateOrder() {}"),
		Extract("surface.js", "", "+// ValidateOrder()\n+/*\n+ValidateOrder()\n+*/"),
		Extract("docs.py", "", "+# ValidateOrder()\n+\"\"\"\n+ValidateOrder()\n+\"\"\""),
		Extract("config.ts", "", "+const message = 'ValidateOrder()'; // ValidateOrder()"),
		Extract("guide.md", "", "+See ValidateOrder() examples."),
		Extract("notes.txt", "", "+ValidateOrder()"),
		Extract("web/app.ts", "", "+ValidateOrder()"),
		Extract("index.js", "", "+function render() { console.log('ready'); }"),
		Extract("src/app.ts", "", "+render(); console.log('ready');"),
		Extract("src/another.ts", "", `+const path = "/orders"`),
		Extract("other.ts", "", `+router.get("/orders", list)`),
		Extract("src/db.ts", "", `+import {auth} from "./auth"`),
	}
	assertIsolated(t, items)
}

func TestAmbiguousDefinitions(t *testing.T) {
	items := []Signals{
		Extract("cats/actions.ts", "", "+export function processOrder() {"),
		Extract("dogs/actions.ts", "", "+export function processOrder() {"),
		Extract("controller.ts", "", "+processOrder()"),
	}
	assertIsolated(t, items)
	items[2] = Extract("controller.ts", "", `+import { processOrder } from "./dogs/actions"
+processOrder()`)
	if hint := Hints(items)[2]; hint != "imports #2" {
		t.Fatalf("expected explicit import only, got %q", hint)
	}
}

func TestOrderAndHints(t *testing.T) {
	items := []Signals{
		Extract("notes.md", "", ""),
		Extract("cart_test.go", "", ""),
		Extract("handler.go", "", "+CreateBasket()\n+VerifyOrder()\n+SaveOrder()"),
		Extract("unrelated.go", "", "println(123)"),
		Extract("cart.go", "", "func CreateBasket() {}"),
		Extract("order.go", "", "func VerifyOrder() {}"),
		Extract("save.go", "", "func SaveOrder() {}"),
	}
	for range 20 {
		if got := Order(items); !slices.Equal(got, []int{2, 4, 5, 6, 1, 0, 3}) {
			t.Fatalf("unexpected permutation %v", got)
		}
		if got := Hints(items); !slices.Equal(got, []string{"", "tests #5", "calls #5, calls #6", "", "", "", ""}) {
			t.Fatalf("batch hints = %q", got)
		}
	}
}

func TestMutualCalls(t *testing.T) {
	items := []Signals{
		Extract("cart.go", "", "func ProcessBasket() { UpdatePricing() }"),
		Extract("price.go", "", "func UpdatePricing() { ProcessBasket() }"),
	}
	for range 20 {
		if got := Hints(items); !slices.Equal(got, []string{"calls #2", "calls #1"}) {
			t.Fatalf("mutual calls changed with map iteration: %q", got)
		}
	}
}

func TestWideParent(t *testing.T) {
	var children []Signals
	for i := range 12 {
		children = append(children, Extract(fmt.Sprintf("src/module%d.go", i), "", fmt.Sprintf("func CommitOrder%d() {}", i)))
	}
	if hint := Hints([]Signals{Union(children), Extract("client.go", "", "+CommitOrder11()")})[1]; hint != "calls #1" {
		t.Fatalf("file metadata displaced the last child's definition: %q", hint)
	}
}

func assertIsolated(t *testing.T, items []Signals) {
	t.Helper()
	hints := Hints(items)
	for i, pos := range Order(items) {
		if i != pos || hints[i] != "" {
			t.Fatalf("unexpected link %d -> %d %q", i, pos, hints[i])
		}
	}
}

func TestLimits(t *testing.T) {
	var lines strings.Builder
	for i := range 200 {
		fmt.Fprintf(&lines, "submitOrder%d()\n", i)
	}
	busy := Extract("gateway.go", "", lines.String())
	decl := Extract("cart.go", "", "func StoreBasket() {}")
	parent := Union([]Signals{busy, decl})
	if len(busy.items) > maxSignals || len(parent.items) > maxSignals {
		t.Fatal("too many signals")
	}
	if hint := Hints([]Signals{parent, Extract("submit.go", "", "StoreBasket()")})[1]; hint != "calls #1" {
		t.Fatalf("dropped a sibling's declaration: %q", hint)
	}
	// A single ubiquitous key must never materialize all pairs.
	items := make([]Signals, 32_000)
	copyOf := Extract("common.ts", "", "+const sharedProjectFlag = true;")
	for i := range items {
		items[i] = copyOf
	}
	assertIsolated(t, items[:maxPeers+1])
	assertIsolated(t, items)
}
