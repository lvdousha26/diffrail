package outline

import (
	"strings"
	"testing"

	"github.com/lvdousha26/diffrail/internal/provider"
)

func riskBlock(name, evidence string) Block {
	d := Detail{Path: name}
	for row := range strings.SplitSeq(evidence, "\n") {
		if strings.HasPrefix(row, "-") {
			d.Old = 10
			d.Deleted++
		} else if strings.HasPrefix(row, "+") {
			d.New = 20
			d.Added++
		}
	}
	return Block{Item: provider.Item{Evidence: evidence}, Detail: d}
}

func TestRiskRules(t *testing.T) {
	for _, tc := range []struct {
		evidence, kind string
	}{
		{"-if user.is_admin:\n+if user.is_authenticated:", "permission"},
		{"-if !allowed(user) { return ErrDenied }", "permission"},
		{"-requireRole('admin')\n+requireRole('user')", "permission"},
		{"-if isAdmin(u) && isOwner(u) {\n+if isAdmin(u) {", "permission"},
		{"-if isAdmin(u) && isOwner(u) {", "permission"},
		{"-@login_required", "authentication"},
		{"-function run() { requireAuth(); return list(); }\n+function run() { return list(); }", "authentication"},
		{"-def run(): validateInput(data)", "validation"},
		{"-if !verifyToken(req) { return }", "authentication"},
		{"-if err := validateInput(request); err != nil {", "validation"},
		{"-schema.validate(body)", "validation"},
		{"+DROP TABLE IF EXISTS cache;", "destructive"},
		{"-DROP TABLE old;\n+DROP TABLE old; DROP TABLE another;", "destructive"},
		{"+TRUNCATE TABLE recent_events;", "destructive"},
		{"+ALTER TABLE profiles DROP COLUMN old_name;", "destructive"},
		{"+db.Exec(\"DELETE FROM cache\")", "destructive"},
		{`+func clean(){ db.Exec("DROP TABLE entries") }`, "destructive"},
		{"+migrations.drop_table('old_events')", "destructive"},
		{"+InsecureSkipVerify: true,", "verification"},
		{`+{"rejectUnauthorized": false}`, "verification"},
		{"+requests.get('https://example.invalid', verify=False)", "verification"},
	} {
		var list RiskList
		list.Add(riskBlock("src/service.go", tc.evidence))
		if list.Total != 1 || len(list.Items) != 1 || list.Items[0].Kind != tc.kind {
			t.Errorf("%s: want %s, got %+v", tc.evidence, tc.kind, list)
		}
	}
}

func TestRiskExclusions(t *testing.T) {
	for _, name := range []string{"tests/queries.sql", "db/seed_test.go", "api.test.js", "api.spec.ts", "test_auth.py", "docs/query.sql", "paper.TEX", "README.md", "paper.pdf", "notes.docx"} {
		var list RiskList
		list.Add(riskBlock(name, "+DROP TABLE tmp;"))
		if list.Total != 0 {
			t.Errorf("unexpected review hint in %s", name)
		}
	}
	for _, evidence := range []string{
		"-if !isAdmin(user) { return ErrDenied }\n+if !isAdmin( user ) { return ErrUnauthorized }",
		"-validateInput(body)\n-record()\n+log()\n+validateInput(body)",
		"-validateInput(a); validateInput(b);\n+validateInput(a);\n+validateInput(b);",
		"-DROP TABLE cache;\n+drop  table cache;",
		"-requireAuth(user)\n+  requireAuth(user) // still checked",
		"-requireRole('admin')\n+requireRole(\"admin\")",
		"+requireAuth(user)\n+validateInput(payload)\n+user.isAdmin()",
		"-InsecureSkipVerify: true,\n+InsecureSkipVerify: false,",
		"+DELETE FROM cache WHERE key = ?;",
		"+// DROP TABLE accounts;\n+# InsecureSkipVerify: true\n+-- truncate table logs;",
		"+/* query example\n+DROP TABLE temp;\n+*/",
		"-log('isAdmin(user)')\n+log('verify=false')",
		"-log('isAdmin')",
		"-// validateInput(body)\n-noop() // requireAuth()",
		"-func validateInput(body any) error {",
		"+value = opts.verify == false",
		"+InsecureSkipVerify: true\ninvalid",
	} {
		var list RiskList
		list.Add(riskBlock("src/example.go", evidence))
		if list.Total != 0 {
			t.Errorf("%s: unexpected hints %+v", evidence, list)
		}
	}
	var list RiskList
	b := riskBlock("snapshot.go", "+DROP TABLE example;")
	b.Detail.Reading = true
	list.Add(b)
	if list.Total != 0 {
		t.Fatal("reading a document or project must not imply edits")
	}
}

func TestRiskSource(t *testing.T) {
	const name = "app.py"
	base := "start()\nif user.is_admin:\n    run()\nshared()\nvalidateInput(data)\nend()\n"
	work := "start()\nif user.is_authenticated:\n    proceed()\nshared()\nend()\n"
	r, s := fixture(t, map[string]string{name: base}, map[string]string{name: work})
	var list RiskList
	for _, block := range collectBlocks(t, r, "all", s.Files[0]) {
		list.Add(block)
	}
	if len(list.Items) != 2 || list.Total != 2 {
		t.Fatalf("expected a weakening and a deletion, got %+v", list)
	}
	first, last := list.Items[0], list.Items[1]
	p := pageAt(t, r, first.Scope, 0, 0)
	if first.Kind != "permission" || first.Path != name || first.Old != 2 || first.New != 2 || p.Total != 2 ||
		p.Lines[0].Text != "if user.is_admin:" || p.Lines[1].Text != "if user.is_authenticated:" {
		t.Fatalf("wrong replacement source: %+v %+v", first, p)
	}
	p = pageAt(t, r, last.Scope, 0, 0)
	if last.Kind != "validation" || last.Old != 5 || last.New != 0 || p.Total != 1 || p.Lines[0].Old != 5 || p.Lines[0].Text != "validateInput(data)" {
		t.Fatalf("wrong deletion source: %+v %+v", last, p)
	}
}

func TestRiskLongLine(t *testing.T) {
	const risk = "TRUNCATE TABLE cache;"
	r, s := fixture(t, nil, map[string]string{"upgrade.sql": strings.Repeat("x", 5000) + "\n" + risk + "\n"})
	var list RiskList
	for _, block := range collectBlocks(t, r, "all", s.Files[0]) {
		list.Add(block)
	}
	if list.Total != 1 || list.Items[0].New != 2 {
		t.Fatalf("lost line after a split record: %+v", list)
	}
	p := pageAt(t, r, list.Items[0].Scope, 0, 0)
	if p.Lines[len(p.Lines)-1].Text != risk {
		t.Fatalf("risk missing from source")
	}
}

func TestRiskBoundAndRollback(t *testing.T) {
	var list RiskList
	list.Add(riskBlock("api.go", "-validateInput(a)\n-validateInput(a)\n+validateInput(a)"))
	if list.Total != 1 || list.Items[0].Old != 11 {
		t.Fatalf("one replacement must not hide two removals: %+v", list)
	}
	next := list
	b := riskBlock("migrations.sql", strings.Repeat("+DROP TABLE cache;\n", 255)+"+DROP TABLE logs;")
	for i := 0; i < maxRisks/256+1; i++ {
		next.Add(b)
	}
	if next.Total != maxRisks+257 || len(next.Items) != maxRisks || list.Total != 1 || len(list.Items) != 1 || list.Items[0].Path != "api.go" {
		t.Fatalf("wrong cap or rollback: %d/%d, original %+v", len(next.Items), next.Total, list)
	}
}

func BenchmarkRiskOrdinaryEdits(b *testing.B) {
	block := riskBlock("app.go", strings.Repeat("-result := render(ctx, previousRecord)\n", 100)+
		strings.TrimSpace(strings.Repeat("+result := render(ctx, updatedRecord)\n", 100)))
	b.SetBytes(int64(len(block.Item.Evidence)))
	b.ReportAllocs()
	for b.Loop() {
		var list RiskList
		list.Add(block)
		if list.Total != 0 {
			b.Fatal("unexpected review hint")
		}
	}
}
