package config

import (
	"os"
	"testing"
)

func TestParseEnvLine(t *testing.T) {
	cases := []struct {
		name  string
		line  string
		key   string
		value string
		ok    bool
	}{
		{"普通键值", "ADMIN_PASSWORD=abc123", "ADMIN_PASSWORD", "abc123", true},
		{"带 CRLF", "ADMIN_PASSWORD=abc123\r", "ADMIN_PASSWORD", "abc123", true},
		{"带 BOM", "\ufeffADMIN_PASSWORD=abc123", "ADMIN_PASSWORD", "abc123", true},
		{"export 前缀", "export ADMIN_PASSWORD=abc123", "ADMIN_PASSWORD", "abc123", true},
		{"双引号", `ADMIN_PASSWORD="abc 123"`, "ADMIN_PASSWORD", "abc 123", true},
		{"单引号", `ADMIN_PASSWORD='abc 123'`, "ADMIN_PASSWORD", "abc 123", true},
		{"空值", "ADMIN_PASSWORD=", "ADMIN_PASSWORD", "", true},
		{"注释", "# ADMIN_PASSWORD=abc123", "", "", false},
		{"空行", "   ", "", "", false},
		{"没有等号", "ADMIN_PASSWORD", "", "", false},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			key, value, ok := parseEnvLine(item.line)
			if ok != item.ok || key != item.key || value != item.value {
				t.Fatalf("parseEnvLine(%q) = (%q, %q, %v)，期望 (%q, %q, %v)",
					item.line, key, value, ok, item.key, item.value, item.ok)
			}
		})
	}
}

func TestLoadReadsAdminPasswordFromEnvFile(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", []byte("ADMIN_PASSWORD=from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 进程环境里已有的变量优先级更高，先清掉才能测 .env。
	old, existed := os.LookupEnv("ADMIN_PASSWORD")
	_ = os.Unsetenv("ADMIN_PASSWORD")
	t.Cleanup(func() {
		if existed {
			_ = os.Setenv("ADMIN_PASSWORD", old)
			return
		}
		_ = os.Unsetenv("ADMIN_PASSWORD")
	})

	if got := Load().AdminPassword; got != "from-file" {
		t.Fatalf("AdminPassword = %q，期望 from-file", got)
	}
}
