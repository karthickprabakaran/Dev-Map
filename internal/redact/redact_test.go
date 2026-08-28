package redact

import "testing"

func TestIsSecretKey(t *testing.T) {
	secrets := []string{"PASSWORD", "DB_PASSWORD", "API_KEY", "api-key", "STRIPE_SECRET", "GITHUB_TOKEN", "AWS_SECRET_ACCESS_KEY", "PRIVATE_KEY"}
	for _, key := range secrets {
		if !IsSecretKey(key) {
			t.Errorf("IsSecretKey(%q) = false, want true", key)
		}
	}
	// Names that describe topology rather than credentials must survive, or
	// the tool would redact the very thing it is trying to show.
	safe := []string{"DATABASE_URL", "REDIS_URL", "PORT", "AUTH_URL", "NODE_ENV", "SERVICE_HOST"}
	for _, key := range safe {
		if IsSecretKey(key) {
			t.Errorf("IsSecretKey(%q) = true, want false", key)
		}
	}
}

func TestValueRedactsSecretsEntirely(t *testing.T) {
	if got := Value("DB_PASSWORD", "hunter2"); got != Placeholder {
		t.Errorf("Value() = %q, want %q", got, Placeholder)
	}
	if got := Value("PORT", "8080"); got != "8080" {
		t.Errorf("Value() = %q", got)
	}
	if got := Value("EMPTY", ""); got != "" {
		t.Errorf("Value() = %q, want empty", got)
	}
}

// A connection string must keep everything that describes the topology and
// lose only the password.
func TestURLKeepsTopologyAndDropsCredentials(t *testing.T) {
	cases := []struct{ in, want string }{
		{"postgres://shop:hunter2@localhost:5432/shop", "postgres://shop:" + Placeholder + "@localhost:5432/shop"},
		{"redis://localhost:6379", "redis://localhost:6379"},
		{"amqp://guest:guest@127.0.0.1:5672/", "amqp://guest:" + Placeholder + "@127.0.0.1:5672/"},
		{"mongodb://user@db:27017/app", "mongodb://user@db:27017/app"},
		{"localhost:5432", "localhost:5432"},
		{"not a url", "not a url"},
	}
	for _, c := range cases {
		if got := URL(c.in); got != c.want {
			t.Errorf("URL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestEnvRedactsEveryValue(t *testing.T) {
	env := Env(map[string]string{
		"DATABASE_URL": "postgres://u:p@localhost:5432/db",
		"API_KEY":      "sk-live-abcdef",
		"PORT":         "3000",
	})
	if env["API_KEY"] != Placeholder {
		t.Errorf("API_KEY = %q", env["API_KEY"])
	}
	if env["DATABASE_URL"] == "postgres://u:p@localhost:5432/db" {
		t.Error("the password in DATABASE_URL survived")
	}
	if env["PORT"] != "3000" {
		t.Errorf("PORT = %q", env["PORT"])
	}
	if Env(nil) != nil {
		t.Error("Env(nil) should stay nil")
	}
}
