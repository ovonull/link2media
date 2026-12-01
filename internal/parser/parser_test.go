package parser

import (
	"strconv"
	"strings"
	"testing"

	"link2media/internal/config"
	"link2media/internal/core"
)

func TestFindParser(t *testing.T) {
	cases := map[string]string{
		"https://www.bilibili.com/video/BV1xx411c7mD":              "bilibili",
		"https://www.douyin.com/video/7069543727328398622":        "douyin",
		"https://www.xiaohongshu.com/explore/6a3c7aa6000000001003e071": "xiaohongshu",
		"https://youtu.be/abcdefghijk":                            "youtube",
		"https://x.com/someone/status/1":                          "twitter",
		"https://weibo.com/1/abc":                                 "weibo",
		"https://www.zhihu.com/question/1":                        "zhihu",
		"https://github.com/yt-dlp/yt-dlp":                        "github",
	}
	for rawURL, expected := range cases {
		item, err := FindParser(rawURL)
		if err != nil || item.Key() != expected {
			t.Fatalf("%s 识别失败：%v", rawURL, err)
		}
	}
	_, err := FindParser("https://www.example.com/video/1")
	if err == nil {
		t.Fatal("未知站点必须被拒绝")
	} else if platformError, ok := err.(*core.PlatformError); !ok || platformError.Code != "unsupported" {
		t.Fatalf("错误码不对：%v", err)
	}
}

func TestQnCandidatesDoNotSkipLevels(t *testing.T) {
	candidates := qnCandidates(2160)
	joined := "," + strings.Join(intsToStrings(candidates), ",") + ","
	if !strings.Contains(joined, ",126,") || !strings.Contains(joined, ",120,") || !strings.Contains(joined, ",80,") {
		t.Fatalf("画质档位缺失：%s", joined)
	}
	if strings.Index(joined, ",120,") > strings.Index(joined, ",80,") {
		t.Fatal("120 必须在 80 之前尝试")
	}
	if strings.Contains(joined, ",127,") || qnCandidates(0)[0] != 127 {
		t.Fatal("不限清晰度时应包含最高档")
	}
}

func TestYtDlpWithoutFFmpegRejectsSeparateTracks(t *testing.T) {
	settings := config.Settings{MaxSizeMB: 200, MaxHeight: 1080}
	formats := []map[string]any{
		{"url": "https://cdn/v.mp4", "height": 1080, "vcodec": "h264", "acodec": "none"},
		{"url": "https://cdn/a.m4a", "height": 0, "vcodec": "none", "acodec": "aac"},
	}
	items, warning := pickYTItems(formats, settings, false)
	if len(items) != 0 || !strings.Contains(warning, "ffmpeg") {
		t.Fatalf("分轨应被拒绝：%d %s", len(items), warning)
	}
	merged := []map[string]any{{"url": "https://cdn/v.mp4", "height": 1080, "vcodec": "h264", "acodec": "aac"}}
	items, warning = pickYTItems(merged, settings, false)
	if len(items) != 1 || warning != "" {
		t.Fatalf("合并格式应可用：%d %s", len(items), warning)
	}
}

func intsToStrings(values []int) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		result = append(result, strconv.Itoa(value))
	}
	return result
}
