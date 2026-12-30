package outline

import (
	"strings"
	"testing"
)

func TestSensitivePath(t *testing.T) {
	for _, name := range []string{
		".env", "apps/web/.ENV.local", "stage/.env.example", "deploy/prod.env",
		"project/.npmrc", ".pypirc", ".netrc", "_netrc", "repo/.git-credentials",
		`profiles\.AWS\config`, ".docker/config.json", ".kube/config", ".ssh/config",
		"example/id_rsa", "data/id_ed25519", "private.PEM", "server.key", "cert.crt",
		"client.p12", "auth.jks", "vault/secrets/local", "部署/.credentials/users",
		"app/secrets.production.yml", "credentials.json", "cloud/service-account-dev.json",
		"gcloud/application_default_credentials.json", "config/secret.yaml", "state.tfstate",
	} {
		if !SensitivePath(name) {
			t.Errorf("expected %q to be excluded", name)
		}
	}
	for _, name := range []string{
		"", "src/auth/login.ts", "src/credentials.go", "tests/secret_test.go",
		"docs/secrets.md", "ui/Password.tsx", "pkg/.environment", "tests/api_key.py",
		"src/token/parse.rs", "src/auth/password/reset.go", "web/auth.css", "configs/notsecret.json", "public/logo.png",
	} {
		if SensitivePath(name) {
			t.Errorf("unexpected exclusion of %q", name)
		}
	}
}

func TestRedact(t *testing.T) {
	value := strings.Repeat("demo", 5)
	begin := "-----BEGIN " + "OPENSSH PRIVATE KEY-----"
	end := strings.Replace(begin, "BEGIN", "END", 1)
	for _, tc := range []struct{ input, want string }{
		{"+12 Authorization: Bearer abc~" + value, "+12 Authorization: Bearer [REDACTED]"},
		{"-5 authorization: Basic " + value + "==", "-5 authorization: Basic [REDACTED]"},
		{`"Authorization": "Basic ` + value + `"`, `"Authorization": "Basic [REDACTED]"`},
		{"git+https://user:" + value + "@example.invalid/path", "git+https://[REDACTED]@example.invalid/path"},
		{"https://user:p@" + value + "@example.invalid/path", "https://[REDACTED]@example.invalid/path"},
		{"redis://" + value + "@localhost", "redis://[REDACTED]@localhost"},
		{"+17 OPENAI_API_KEY=" + value, "+17 OPENAI_API_KEY=[REDACTED]"},
		{`-3 {"password": "a \"` + value + ` with spaces", "timeout": 7}`, `-3 {"password": [REDACTED], "timeout": 7}`},
		{"clientSecret: '" + value + " phrase'", "clientSecret: [REDACTED]"},
		{"apiKey := `" + value + "`", "apiKey := [REDACTED]"},
		{"DB_PASSWORD=${PASS:-" + value + "}", "DB_PASSWORD=[REDACTED]"},
		{"-2 secret = \"" + value + "\n+2 retry()", "-2 secret = [REDACTED]\n+2 retry()"},
		{"-1 passphrase=" + value + "\n+1 ACCESS_TOKEN=" + value, "-1 passphrase=[REDACTED]\n+1 ACCESS_TOKEN=[REDACTED]"},
		{"+1 " + begin + "\n+2 " + value + "\n+3 " + end + "\n+4 next()", "+1 [REDACTED]\n+4 next()"},
		{begin + "\n" + value, "[REDACTED]"},
		{value + "\n" + end + "\n+4 next()", "[REDACTED]\n+4 next()"},
		{"-7 " + strings.Repeat(value, 3) + "==", "-7 [REDACTED]"},
	} {
		if got := Redact(tc.input); got != tc.want {
			t.Errorf("Redact(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestRedactTokenFormats(t *testing.T) {
	value := strings.Repeat("demo", 6)
	for _, prefix := range []string{"sk-proj-", "sk-ant-", "sk_live_", "ghp_", "github_pat_",
		"glpat-", "xoxb-", "npm_", "AKIA", "AIza", "eyJ" + value + "." + value + "."} {
		if got := Redact("+3 send('" + prefix + value + "')"); got != "+3 send('[REDACTED]')" {
			t.Errorf("unexpected token replacement %q", got)
		}
	}
}

func TestRedactKeepsCode(t *testing.T) {
	for _, input := range []string{
		"const password = process.env.DB_PASSWORD", `token := os.Getenv("API_TOKEN")`,
		"APP_SECRET=${SECRET}", `token = os.environ['TOKEN']`,
		"if password == expected {", "+9 func Login(password string) error {",
		"tokenCount += 1", "const secretName = 'url'", "https://example.invalid/users/guest@example.invalid",
		"src/task-scheduling-helpers.go", "registerAuthHandler()",
	} {
		if got := Redact(input); got != input {
			t.Errorf("changed %q to %q", input, got)
		}
	}
}
