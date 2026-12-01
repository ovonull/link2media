package service

import (
	"strings"
	"testing"

	"link2media/internal/config"
	"link2media/internal/core"
)

func testSettings(overrides func(*config.Settings)) config.Settings {
	settings := config.Settings{
		MaxSizeMB: 200, MaxDurationSec: 900, MaxHeight: 1080,
		MaxImages: 5, SignSecret: "test-secret", SignTTL: 600,
		DownloadEnabled: true,
	}
	if overrides != nil {
		overrides(&settings)
	}
	return settings
}

func result(items []core.MediaItem, duration int) *core.ParseResult {
	return &core.ParseResult{
		Platform: "bilibili", PlatformName: "哔哩哔哩", Kind: "video",
		Title: "测试视频", Duration: duration, Items: items,
		Extra: map[string]string{},
	}
}

func TestShapeBlocksOverDuration(t *testing.T) {
	data := Shape(result([]core.MediaItem{{URL: "https://cdn/x.mp4"}}, 1200), testSettings(nil))
	if len(data["items"].([]map[string]any)) != 0 || !strings.Contains(data["warning"].(string), "超过上限") {
		t.Fatalf("超时应拒绝下载：%v", data)
	}
	if data["kind"] != "title" {
		t.Fatal("超时应降级为仅标题")
	}
}

func TestShapeFiltersBySizeAndImages(t *testing.T) {
	items := []core.MediaItem{
		{URL: "https://cdn/big.mp4", Size: 300 * 1024 * 1024},
		{URL: "https://cdn/ok.mp4", Size: 10 * 1024 * 1024},
	}
	data := Shape(result(items, 60), testSettings(nil))
	filtered := data["items"].([]map[string]any)
	if len(filtered) != 1 || filtered[0]["url"] != "https://cdn/ok.mp4" {
		t.Fatalf("体积过滤失败：%v", filtered)
	}

	images := []core.MediaItem{}
	for i := 0; i < 8; i++ {
		images = append(images, core.MediaItem{URL: "https://cdn/" + string(rune('a'+i)) + ".jpg", Kind: "image"})
	}
	data = Shape(result(images, 60), testSettings(nil))
	if len(data["items"].([]map[string]any)) != 5 {
		t.Fatal("图集张数上限失败")
	}
}

func TestShapeSignedDownloadURL(t *testing.T) {
	data := Shape(result([]core.MediaItem{{URL: "https://cdn/x.mp4"}}, 60), testSettings(nil))
	link := data["items"].([]map[string]any)[0]["download_url"].(string)
	if !strings.HasPrefix(link, "/api/download?") || !strings.Contains(link, "sign=") {
		t.Fatalf("签名链接不对：%s", link)
	}

	data = Shape(result([]core.MediaItem{{URL: "https://cdn/x.mp4"}}, 60), testSettings(func(s *config.Settings) {
		s.DownloadEnabled = false
	}))
	if data["items"].([]map[string]any)[0]["download_url"] != "" {
		t.Fatal("关闭下载后不应给出链接")
	}
}
