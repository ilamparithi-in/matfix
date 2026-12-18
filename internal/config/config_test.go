package config_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ilamparithi-in/matfix/internal/config"
)

func minimalValidConfig() *config.Config {
	return &config.Config{
		Server: config.ServerConfig{BindAddr: ":8080"},
		Accounts: []config.AccountConfig{
			{
				ID:            "main",
				HomeserverURL: "https://matrix.example.com",
				UserID:        "@bot:example.com",
				AccessToken:   "token123",
			},
		},
		Database: config.DatabaseConfig{Driver: "sqlite", Path: "test.db"},
		Admin:    config.AdminConfig{SocketPath: "/tmp/test.sock"},
		Queue:    config.QueueConfig{Concurrency: 1},
		Crypto:   config.CryptoConfig{TrustPolicy: config.TrustPolicyTOFU},
		Logging:  config.LoggingConfig{Format: config.LogFormatJSON},
	}
}

func TestValidate_Valid(t *testing.T) {
	if err := config.Validate(minimalValidConfig()); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}
}

func TestValidate_NoAccounts(t *testing.T) {
	cfg := minimalValidConfig()
	cfg.Accounts = nil
	if err := config.Validate(cfg); err == nil {
		t.Fatal("expected error for empty accounts, got nil")
	}
}

func TestValidate_MissingAccountID(t *testing.T) {
	cfg := minimalValidConfig()
	cfg.Accounts[0].ID = ""
	if err := config.Validate(cfg); err == nil {
		t.Fatal("expected error for missing account id, got nil")
	}
}

func TestValidate_MissingHomeserverURL(t *testing.T) {
	cfg := minimalValidConfig()
	cfg.Accounts[0].HomeserverURL = ""
	if err := config.Validate(cfg); err == nil {
		t.Fatal("expected error for missing homeserver_url, got nil")
	}
}

func TestValidate_MissingAccessToken(t *testing.T) {
	cfg := minimalValidConfig()
	cfg.Accounts[0].AccessToken = ""
	if err := config.Validate(cfg); err == nil {
		t.Fatal("expected error for missing access_token, got nil")
	}
}

func TestValidate_InvalidTrustPolicy(t *testing.T) {
	cfg := minimalValidConfig()
	cfg.Crypto.TrustPolicy = "unknown"
	if err := config.Validate(cfg); err == nil {
		t.Fatal("expected error for invalid trust_policy, got nil")
	}
}

func TestValidate_InvalidLogFormat(t *testing.T) {
	cfg := minimalValidConfig()
	cfg.Logging.Format = "xml"
	if err := config.Validate(cfg); err == nil {
		t.Fatal("expected error for invalid log format, got nil")
	}
}

func TestValidate_ZeroConcurrency(t *testing.T) {
	cfg := minimalValidConfig()
	cfg.Queue.Concurrency = 0
	if err := config.Validate(cfg); err == nil {
		t.Fatal("expected error for zero concurrency, got nil")
	}
}

func TestValidate_NegativeMaxRetries(t *testing.T) {
	cfg := minimalValidConfig()
	cfg.RetryPolicy.MaxRetries = -1
	if err := config.Validate(cfg); err == nil {
		t.Fatal("expected error for negative max_retries, got nil")
	}
}

func writeMinimalYAML(t *testing.T) string {
	t.Helper()
	f, err := os.CreateTemp("", "matfix-*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(f.Name()) })
	_, _ = f.WriteString(`accounts:
  - id: test
    homeserver_url: https://matrix.example.com
    user_id: "@bot:example.com"
    access_token: token123
`)
	f.Close()
	return f.Name()
}

func TestLoad_Defaults(t *testing.T) {
	cfg, err := config.Load(writeMinimalYAML(t))
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.Server.BindAddr != ":8080" {
		t.Errorf("default bind_addr: got %q, want %q", cfg.Server.BindAddr, ":8080")
	}
	if cfg.Admin.SocketPath != config.DefaultSocketPath() {
		t.Errorf("default socket_path: got %q, want %q", cfg.Admin.SocketPath, config.DefaultSocketPath())
	}
	if cfg.Queue.Concurrency != 4 {
		t.Errorf("default concurrency: got %d, want 4", cfg.Queue.Concurrency)
	}
	if cfg.Crypto.TrustPolicy != config.TrustPolicyTOFU {
		t.Errorf("default trust_policy: got %q, want %q", cfg.Crypto.TrustPolicy, config.TrustPolicyTOFU)
	}
}

func TestLoad_EnvOverride(t *testing.T) {
	t.Setenv("MATFIX_SERVER_BIND_ADDR", ":9999")
	t.Setenv("MATFIX_LOGGING_LEVEL", "debug")

	cfg, err := config.Load(writeMinimalYAML(t))
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.Server.BindAddr != ":9999" {
		t.Errorf("env override bind_addr: got %q, want %q", cfg.Server.BindAddr, ":9999")
	}
	if cfg.Logging.Level != "debug" {
		t.Errorf("env override logging level: got %q, want %q", cfg.Logging.Level, "debug")
	}
}

func TestLoad_MissingFile(t *testing.T) {
	_, err := config.Load("/nonexistent/path/config.yaml")
	if err == nil {
		t.Fatal("expected error for missing file, got nil")
	}
}

func TestLoad_InvalidYAML(t *testing.T) {
	f, err := os.CreateTemp("", "matfix-*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(f.Name()) })
	_, _ = f.WriteString(": invalid: yaml: {{{{")
	f.Close()

	_, err = config.Load(f.Name())
	if err == nil {
		t.Fatal("expected error for invalid YAML, got nil")
	}
}

func TestLoad_WebhooksFileResolution(t *testing.T) {
	dir := t.TempDir()

	// 1. Explicit relative path resolves relative to config file directory
	relConf := filepath.Join(dir, "sub", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(relConf), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(relConf, []byte(`accounts:
  - id: test
    homeserver_url: https://matrix.example.com
    user_id: "@bot:example.com"
    access_token: token123
webhooks:
  file: custom-webhooks.yaml
`), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(relConf)
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	expectedRel := filepath.Join(dir, "sub", "custom-webhooks.yaml")
	if cfg.Webhooks.File != expectedRel {
		t.Errorf("webhooks.file relative resolution: got %q, want %q", cfg.Webhooks.File, expectedRel)
	}

	// 2. Default webhooks.yaml also resolves relative to config file directory
	defConf := filepath.Join(dir, "defaults", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(defConf), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(defConf, []byte(`accounts:
  - id: test
    homeserver_url: https://matrix.example.com
    user_id: "@bot:example.com"
    access_token: token123
`), 0644); err != nil {
		t.Fatal(err)
	}

	cfgDef, err := config.Load(defConf)
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	expectedDef := filepath.Join(dir, "defaults", "webhooks.yaml")
	if cfgDef.Webhooks.File != expectedDef {
		t.Errorf("webhooks.file default resolution: got %q, want %q", cfgDef.Webhooks.File, expectedDef)
	}

	// 3. Absolute path is preserved as-is
	absFile := filepath.Join(dir, "other", "webhooks.yaml")
	absConf := filepath.Join(dir, "abs", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(absConf), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(absConf, []byte(fmt.Sprintf(`accounts:
  - id: test
    homeserver_url: https://matrix.example.com
    user_id: "@bot:example.com"
    access_token: token123
webhooks:
  file: %s
`, absFile)), 0644); err != nil {
		t.Fatal(err)
	}

	cfgAbs, err := config.Load(absConf)
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfgAbs.Webhooks.File != absFile {
		t.Errorf("webhooks.file absolute path preservation: got %q, want %q", cfgAbs.Webhooks.File, absFile)
	}
}

func TestLoad_RelativePathsAndLoggingFile(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "conf", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(confPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(confPath, []byte(`accounts:
  - id: test
    homeserver_url: https://matrix.example.com
    user_id: "@bot:example.com"
    access_token: token123
database:
  path: data/matfix.db
logging:
  file: logs/matfix.log
`), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(confPath)
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	wantDB := filepath.Join(dir, "conf", "data", "matfix.db")
	if cfg.Database.Path != wantDB {
		t.Errorf("database.path resolution: got %q, want %q", cfg.Database.Path, wantDB)
	}
	wantLog := filepath.Join(dir, "conf", "logs", "matfix.log")
	if cfg.Logging.File != wantLog {
		t.Errorf("logging.file resolution: got %q, want %q", cfg.Logging.File, wantLog)
	}

	// :memory: and file: URIs must be preserved untouched.
	t.Setenv("MATFIX_DATABASE_PATH", ":memory:")
	t.Setenv("MATFIX_LOGGING_FILE", filepath.Join(dir, "override.log"))
	cfgMem, err := config.Load(confPath)
	if err != nil {
		t.Fatalf("Load() :memory: error: %v", err)
	}
	if cfgMem.Database.Path != ":memory:" {
		t.Errorf("database.path :memory: got %q, want :memory:", cfgMem.Database.Path)
	}
	if cfgMem.Logging.File != filepath.Join(dir, "override.log") {
		t.Errorf("logging.file env override got %q", cfgMem.Logging.File)
	}
}
