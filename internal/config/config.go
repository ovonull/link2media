// 配置读取：环境变量优先，.env 只补缺口。
package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

type Settings struct {
	MaxSizeMB       int
	MaxDurationSec  int
	MaxHeight       int
	MaxImages       int
	RequestTimeout  int
	Proxy           string
	DownloadEnabled bool
	SignSecret      string
	SignTTL         int
	Platforms       map[string]bool
	BilibiliCookie  string
	DouyinCookie    string
	XHSCookie       string
	WeiboCookie     string
	ZhihuCookie     string
	Host            string
	Port            int
	WebDir          string
	YtDlpBin        string
	InsecureTLS     bool
	TrustSysProxy   bool
}

var defaultPlatforms = []string{
	"bilibili", "youtube", "twitter", "douyin",
	"xiaohongshu", "weibo", "zhihu", "github",
}

func Load() Settings {
	loadEnvFile()

	secret := env("SIGN_SECRET", "")
	if secret == "" {
		buf := make([]byte, 16)
		_, _ = rand.Read(buf)
		secret = hex.EncodeToString(buf)
	}

	platforms := map[string]bool{}
	for _, key := range strings.Split(env("PLATFORMS", strings.Join(defaultPlatforms, ",")), ",") {
		key = strings.TrimSpace(key)
		if key != "" {
			platforms[key] = true
		}
	}
	ytDlpBin := env("YTDLP_BIN", "")
	if ytDlpBin == "" {
		ytDlpBin = defaultYtDlpBin()
	}

	return Settings{
		MaxSizeMB:       envInt("MAX_SIZE_MB", 200),
		MaxDurationSec:  envInt("MAX_DURATION_SEC", 900),
		MaxHeight:       envInt("MAX_HEIGHT", 2160),
		MaxImages:       envInt("MAX_IMAGES", 5),
		RequestTimeout:  envInt("REQUEST_TIMEOUT", 20),
		Proxy:           env("PROXY", ""),
		DownloadEnabled: envBool("DOWNLOAD_ENABLED", true),
		SignSecret:      secret,
		SignTTL:         envInt("SIGN_TTL", 1800),
		Platforms:       platforms,
		BilibiliCookie:  env("BILIBILI_COOKIE", ""),
		DouyinCookie:    env("DOUYIN_COOKIE", ""),
		XHSCookie:       env("XHS_COOKIE", ""),
		WeiboCookie:     env("WEIBO_COOKIE", ""),
		ZhihuCookie:     env("ZHIHU_COOKIE", ""),
		Host:            env("HOST", "0.0.0.0"),
		Port:            envInt("PORT", 8090),
		WebDir:          "web",
		YtDlpBin:        ytDlpBin,
		InsecureTLS:     envBool("INSECURE_TLS", false),
		TrustSysProxy:   envBool("TRUST_SYSTEM_PROXY", false),
	}
}

func loadEnvFile() {
	paths := []string{".env"}
	if exe, err := os.Executable(); err == nil {
		paths = append(paths, filepath.Join(filepath.Dir(exe), ".env"))
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			key, value, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			key = strings.TrimSpace(key)
			value = strings.Trim(strings.TrimSpace(value), "\"'")
			if key != "" {
				if _, exists := os.LookupEnv(key); !exists {
					_ = os.Setenv(key, value)
				}
			}
		}
		return
	}
}

func defaultYtDlpBin() string {
	name := "yt-dlp_linux"
	if runtime.GOOS == "windows" {
		name = "yt-dlp.exe"
	}
	path := filepath.Join("bin", name)
	if _, err := os.Stat(path); err == nil {
		return path
	}
	return "yt-dlp"
}

func env(key, fallback string) string {
	value, ok := os.LookupEnv(key)
	if !ok {
		return fallback
	}
	return strings.TrimSpace(value)
}

func envInt(key string, fallback int) int {
	raw := env(key, "")
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}

func envBool(key string, fallback bool) bool {
	raw := strings.ToLower(env(key, ""))
	if raw == "" {
		return fallback
	}
	return raw == "1" || raw == "true" || raw == "yes" || raw == "on"
}
