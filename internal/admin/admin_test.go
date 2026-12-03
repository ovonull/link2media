package admin

import (
	"testing"

	"link2media/internal/config"
)

func TestMaskedConfigHidesYouTubeCookie(t *testing.T) {
	settings := config.Settings{YouTubeCookie: "SECRET_VALUE"}
	payload := MaskedConfig(settings)
	values := payload["values"].(map[string]string)
	flags := payload["flags"].(map[string]bool)

	if values["YOUTUBE_COOKIE"] != "" {
		t.Fatal("Cookie 明文不能回显")
	}
	if !flags["has_youtube_cookie"] {
		t.Fatal("必须报告 YouTube Cookie 已配置，否则后台显示未配置")
	}
}
