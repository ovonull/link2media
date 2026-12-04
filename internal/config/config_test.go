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

func TestApplyEditableKeepsOtherCookies(t *testing.T) {
	base := Settings{
		BilibiliCookie: "bili-old", DouyinCookie: "douyin-old",
		XHSCookie: "xhs-old", YouTubeCookie: "yt-old",
	}
	// 前端保存时提交所有字段，未改动的输入框是空字符串。
	values := map[string]string{
		"BILIBILI_COOKIE": "", "DOUYIN_COOKIE": "douyin-new",
		"XHS_COOKIE": "", "YOUTUBE_COOKIE": "", "YOUTUBE_COOKIES_FILE": "",
	}
	clear := map[string]bool{}
	next := base.ApplyEditable(values, clear)
	if next.DouyinCookie != "douyin-new" {
		t.Fatalf("新 Cookie 未生效：%s", next.DouyinCookie)
	}
	if next.BilibiliCookie != "bili-old" || next.XHSCookie != "xhs-old" || next.YouTubeCookie != "yt-old" {
		t.Fatalf("其它 Cookie 被清空：bili=%s xhs=%s yt=%s",
			next.BilibiliCookie, next.XHSCookie, next.YouTubeCookie)
	}
}

func TestApplyEditableClearsOnlyRequestedCookie(t *testing.T) {
	base := Settings{BilibiliCookie: "bili-old", DouyinCookie: "douyin-old", YouTubeCookie: "yt-old"}
	values := map[string]string{
		"BILIBILI_COOKIE": "", "DOUYIN_COOKIE": "", "YOUTUBE_COOKIE": "",
	}
	clear := map[string]bool{"DOUYIN_COOKIE": true}
	next := base.ApplyEditable(values, clear)
	if next.DouyinCookie != "" {
		t.Fatal("点清除的 Cookie 应被清空")
	}
	if next.BilibiliCookie != "bili-old" || next.YouTubeCookie != "yt-old" {
		t.Fatal("未点清除的 Cookie 应保留")
	}
}

func TestMergeAutoCleanDefaultOn(t *testing.T) {
	s := Load()
	if !s.MergeAutoClean {
		t.Fatal("自动清理应默认开启")
	}
	if s.EditableValues()["MERGE_AUTO_CLEAN"] != "true" {
		t.Fatal("后台应能看到自动清理开关")
	}
}

func TestMergeAutoCleanToggle(t *testing.T) {
	s := Settings{MergeAutoClean: true}
	next := s.ApplyEditable(map[string]string{"MERGE_AUTO_CLEAN": "false"}, map[string]bool{})
	if next.MergeAutoClean {
		t.Fatal("关闭自动清理未生效")
	}
	next2 := next.ApplyEditable(map[string]string{"MERGE_AUTO_CLEAN": "true"}, map[string]bool{})
	if !next2.MergeAutoClean {
		t.Fatal("开启自动清理未生效")
	}
}

func TestThemeConfig(t *testing.T) {
	s := Settings{Theme: "dark"}
	next := s.ApplyEditable(map[string]string{"THEME": "light"}, map[string]bool{})
	if next.Theme != "light" {
		t.Fatalf("主题切换未生效：%s", next.Theme)
	}
	if next.EditableValues()["THEME"] != "light" {
		t.Fatal("后台应能看到主题配置")
	}
	// 非法值回落到 dark。
	bad := s.ApplyEditable(map[string]string{"THEME": "pink"}, map[string]bool{})
	if bad.Theme != "dark" {
		t.Fatalf("非法主题应回落 dark：%s", bad.Theme)
	}
}

func TestNormalizeTheme(t *testing.T) {
	for raw, want := range map[string]string{
		"auto": "auto", "LIGHT": "light", " dark ": "dark", "": "dark", "x": "dark",
	} {
		if got := normalizeTheme(raw); got != want {
			t.Fatalf("normalizeTheme(%q) = %q, want %q", raw, got, want)
		}
	}
}
