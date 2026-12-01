package util

import (
	"strings"
	"testing"
	"time"
)

func TestExtractURLFromShareText(t *testing.T) {
	text := "8.88 复制打开抖音，看看【某某的作品】超好看 https://v.douyin.com/iAbCdEf/ 复制此链接"
	if got := ExtractURL(text); got != "https://v.douyin.com/iAbCdEf/" {
		t.Fatalf("提取失败：%s", got)
	}
	if got := ExtractURL("没有链接的一段话"); got != "" {
		t.Fatalf("空结果不对：%s", got)
	}
}

func TestCleanURLKeepsXSHToken(t *testing.T) {
	raw := "https://www.xiaohongshu.com/explore/6a3c7aa6000000001003e071?xsec_token=ABC123&xsec_source=pc_feed&spm_id_from=333.1007"
	cleaned := CleanURL(raw)
	if !strings.Contains(cleaned, "xsec_token=ABC123") || strings.Contains(cleaned, "spm_id_from") {
		t.Fatalf("清洗结果不对：%s", cleaned)
	}
}

func TestSignatureRoundtripAndTamper(t *testing.T) {
	url := "https://cdn.example.com/x.mp4"
	signature, expires := SignURL("secret", "bilibili", url, 600)
	if !VerifySignature("secret", "bilibili", url, expires, signature) {
		t.Fatal("正常签名应当通过")
	}
	if VerifySignature("secret", "douyin", url, expires, signature) ||
		VerifySignature("secret", "bilibili", url+"x", expires, signature) ||
		VerifySignature("other", "bilibili", url, expires, signature) {
		t.Fatal("篡改后必须失败")
	}
	if VerifySignature("secret", "bilibili", url, time.Now().Unix()-1, signature) {
		t.Fatal("过期签名必须失败")
	}
}

func TestIsPublicURL(t *testing.T) {
	for _, raw := range []string{"http://127.0.0.1/a", "http://localhost/a", "http://10.0.0.5/a", "ftp://example.com/a"} {
		if IsPublicURL(raw) {
			t.Fatalf("内网地址不应通过：%s", raw)
		}
	}
	if !IsPublicURL("https://upos-sz-mirrorcos.bilivideo.com/x.mp4") {
		t.Fatal("公网地址应当通过")
	}
}

func TestFormatHelpers(t *testing.T) {
	if FormatSize(0) != "" || FormatSize(512) != "512B" || FormatSize(1024) != "1.0KB" {
		t.Fatal("体积格式化不对")
	}
	if FormatDuration(45) != "0:45" || FormatDuration(2055) != "34:15" || FormatDuration(3725) != "1:02:05" {
		t.Fatal("时长格式化不对")
	}
	if QualityLabel(1080, "") != "1080P" || QualityLabel(0, "原画") != "原画" {
		t.Fatal("画质标签不对")
	}
}
