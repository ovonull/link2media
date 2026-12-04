// 配置读取：进程环境变量 > 后台保存的配置 > .env > 默认值。
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

type Settings struct {
	MaxSizeMB          int
	MaxDurationSec     int
	MaxHeight          int
	MaxImages          int
	RequestTimeout     int
	Proxy              string
	DownloadEnabled    bool
	SignSecret         string
	SignTTL            int
	Platforms          map[string]bool
	BilibiliCookie     string
	DouyinCookie       string
	XHSCookie          string
	WeiboCookie        string
	ZhihuCookie        string
	YouTubeCookie      string
	YouTubeCookiesFile string
	Host               string
	Port               int
	WebDir             string
	YtDlpBin           string
	InsecureTLS        bool
	TrustSysProxy      bool
	AdminPassword      string
	AdminSecret        string
	DataDir            string
	HeadCode           string
	BodyCode           string
	MergeAutoClean     bool
	Theme              string
}

var defaultPlatforms = []string{
	"bilibili", "youtube", "twitter", "douyin",
	"xiaohongshu", "weibo", "zhihu", "github",
}

var editableKeys = []string{
	"MAX_SIZE_MB", "MAX_DURATION_SEC", "MAX_HEIGHT", "MAX_IMAGES",
	"REQUEST_TIMEOUT", "PROXY", "DOWNLOAD_ENABLED", "SIGN_SECRET", "SIGN_TTL",
	"PLATFORMS", "BILIBILI_COOKIE", "DOUYIN_COOKIE", "XHS_COOKIE",
	"WEIBO_COOKIE", "ZHIHU_COOKIE", "INSECURE_TLS", "TRUST_SYSTEM_PROXY",
	"HEAD_CODE", "BODY_CODE", "YOUTUBE_COOKIE", "YOUTUBE_COOKIES_FILE",
	"MERGE_AUTO_CLEAN", "THEME",
}

func Load() Settings {
	processEnv := map[string]bool{}
	for _, item := range os.Environ() {
		key, _, ok := strings.Cut(item, "=")
		if ok {
			processEnv[key] = true
		}
	}
	loadEnvFile()
	overrides := loadOverrides(filepath.Join("data", "admin-config.json"))

	get := func(key, fallback string) string {
		if processEnv[key] {
			return env(key, fallback)
		}
		if value, ok := overrides[key]; ok {
			return value
		}
		return env(key, fallback)
	}
	getInt := func(key string, fallback int) int {
		return parseInt(get(key, ""), fallback)
	}
	getBool := func(key string, fallback bool) bool {
		return parseBool(get(key, ""), fallback)
	}

	secret := get("SIGN_SECRET", "")
	if secret == "" {
		secret = randomHex(16)
	}
	adminSecret := env("ADMIN_SESSION_SECRET", "")
	if adminSecret == "" {
		adminSecret = randomHex(16)
	}
	platforms := map[string]bool{}
	for _, key := range strings.Split(get("PLATFORMS", strings.Join(defaultPlatforms, ",")), ",") {
		key = strings.TrimSpace(key)
		if key != "" {
			platforms[key] = true
		}
	}
	ytDlpBin := get("YTDLP_BIN", "")
	if ytDlpBin == "" {
		ytDlpBin = defaultYtDlpBin()
	}

	return Settings{
		MaxSizeMB:          getInt("MAX_SIZE_MB", 0),
		MaxDurationSec:     getInt("MAX_DURATION_SEC", 0),
		MaxHeight:          getInt("MAX_HEIGHT", 2160),
		MaxImages:          getInt("MAX_IMAGES", 0),
		RequestTimeout:     getInt("REQUEST_TIMEOUT", 20),
		Proxy:              get("PROXY", ""),
		DownloadEnabled:    getBool("DOWNLOAD_ENABLED", true),
		SignSecret:         secret,
		SignTTL:            getInt("SIGN_TTL", 1800),
		Platforms:          platforms,
		BilibiliCookie:     get("BILIBILI_COOKIE", ""),
		DouyinCookie:       get("DOUYIN_COOKIE", ""),
		XHSCookie:          get("XHS_COOKIE", ""),
		WeiboCookie:        get("WEIBO_COOKIE", ""),
		ZhihuCookie:        get("ZHIHU_COOKIE", ""),
		YouTubeCookie:      get("YOUTUBE_COOKIE", ""),
		YouTubeCookiesFile: get("YOUTUBE_COOKIES_FILE", "/app/data/youtube-cookies.txt"),
		Host:               env("HOST", "0.0.0.0"),
		Port:               parseInt(env("PORT", ""), 8090),
		WebDir:             "web",
		YtDlpBin:           ytDlpBin,
		InsecureTLS:        getBool("INSECURE_TLS", false),
		TrustSysProxy:      getBool("TRUST_SYSTEM_PROXY", false),
		AdminPassword:      env("ADMIN_PASSWORD", ""),
		AdminSecret:        adminSecret,
		DataDir:            "data",
		HeadCode:           get("HEAD_CODE", ""),
		BodyCode:           get("BODY_CODE", ""),
		MergeAutoClean:     getBool("MERGE_AUTO_CLEAN", true),
		Theme:              normalizeTheme(get("THEME", "dark")),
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
			key, value, ok := parseEnvLine(line)
			if !ok {
				continue
			}
			if _, exists := os.LookupEnv(key); !exists {
				_ = os.Setenv(key, value)
			}
		}
		return
	}
}

// parseEnvLine 解析一行 KEY=VALUE，忽略空行和注释。
// 兼容 BOM、CRLF、export 前缀、值两侧引号。
func parseEnvLine(line string) (string, string, bool) {
	line = strings.TrimPrefix(line, "\ufeff")
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false
	}
	line = strings.TrimPrefix(line, "export ")
	key, value, ok := strings.Cut(line, "=")
	if !ok {
		return "", "", false
	}
	key = strings.TrimSpace(strings.TrimPrefix(key, "\ufeff"))
	value = strings.TrimSpace(value)
	if len(value) >= 2 {
		quote := value[0]
		if (quote == '"' || quote == '\'') && value[len(value)-1] == quote {
			value = value[1 : len(value)-1]
		}
	}
	if key == "" {
		return "", "", false
	}
	return key, value, true
}

func loadOverrides(path string) map[string]string {
	result := map[string]string{}
	data, err := os.ReadFile(path)
	if err != nil {
		return result
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return result
	}
	return result
}

// EditableValues 返回后台可编辑的键值，空值表示未设置。
func (s Settings) EditableValues() map[string]string {
	values := map[string]string{
		"MAX_SIZE_MB":          strconv.Itoa(s.MaxSizeMB),
		"MAX_DURATION_SEC":     strconv.Itoa(s.MaxDurationSec),
		"MAX_HEIGHT":           strconv.Itoa(s.MaxHeight),
		"MAX_IMAGES":           strconv.Itoa(s.MaxImages),
		"REQUEST_TIMEOUT":      strconv.Itoa(s.RequestTimeout),
		"PROXY":                s.Proxy,
		"DOWNLOAD_ENABLED":     boolText(s.DownloadEnabled),
		"SIGN_SECRET":          s.SignSecret,
		"SIGN_TTL":             strconv.Itoa(s.SignTTL),
		"PLATFORMS":            strings.Join(s.platformList(), ","),
		"BILIBILI_COOKIE":      s.BilibiliCookie,
		"DOUYIN_COOKIE":        s.DouyinCookie,
		"XHS_COOKIE":           s.XHSCookie,
		"WEIBO_COOKIE":         s.WeiboCookie,
		"ZHIHU_COOKIE":         s.ZhihuCookie,
		"YOUTUBE_COOKIE":       s.YouTubeCookie,
		"YOUTUBE_COOKIES_FILE": s.YouTubeCookiesFile,
		"INSECURE_TLS":         boolText(s.InsecureTLS),
		"TRUST_SYSTEM_PROXY":   boolText(s.TrustSysProxy),
		"HEAD_CODE":            s.HeadCode,
		"BODY_CODE":            s.BodyCode,
		"MERGE_AUTO_CLEAN":     boolText(s.MergeAutoClean),
		"THEME":                s.Theme,
	}
	return values
}

func (s Settings) platformList() []string {
	result := []string{}
	for _, key := range defaultPlatforms {
		if s.Platforms[key] {
			result = append(result, key)
		}
	}
	for key, enabled := range s.Platforms {
		if enabled && !contains(result, key) {
			result = append(result, key)
		}
	}
	return result
}

func (s Settings) ConfigPath() string {
	return filepath.Join(s.DataDir, "admin-config.json")
}

// ApplyEditable 用后台提交的值生成新配置，不改原对象。
func (s Settings) ApplyEditable(values map[string]string, clearCookies map[string]bool) Settings {
	result := s
	result.Platforms = map[string]bool{}
	for key, enabled := range s.Platforms {
		result.Platforms[key] = enabled
	}
	value := func(key string) string {
		if item, ok := values[key]; ok {
			return strings.TrimSpace(item)
		}
		return ""
	}
	if raw, ok := values["PLATFORMS"]; ok {
		result.Platforms = map[string]bool{}
		for _, key := range strings.Split(raw, ",") {
			key = strings.TrimSpace(key)
			if key != "" {
				result.Platforms[key] = true
			}
		}
	}
	// 所有 Cookie 统一处理：空值=不修改，只有 clear 里标了才清空。
	// 前端每次保存会提交全部字段，未改动的输入框是空字符串。
	cookieTargets := map[string]*string{
		"BILIBILI_COOKIE": &result.BilibiliCookie,
		"DOUYIN_COOKIE":   &result.DouyinCookie,
		"XHS_COOKIE":      &result.XHSCookie,
		"WEIBO_COOKIE":    &result.WeiboCookie,
		"ZHIHU_COOKIE":    &result.ZhihuCookie,
		"YOUTUBE_COOKIE":  &result.YouTubeCookie,
	}
	for name, target := range cookieTargets {
		if clearCookies[name] {
			*target = ""
			continue
		}
		if raw, ok := values[name]; ok && raw != "" {
			*target = raw
		}
	}

	result.MaxSizeMB = parseInt(value("MAX_SIZE_MB"), s.MaxSizeMB)
	result.MaxDurationSec = parseInt(value("MAX_DURATION_SEC"), s.MaxDurationSec)
	result.MaxHeight = parseInt(value("MAX_HEIGHT"), s.MaxHeight)
	result.MaxImages = parseInt(value("MAX_IMAGES"), s.MaxImages)
	result.RequestTimeout = parseInt(value("REQUEST_TIMEOUT"), s.RequestTimeout)
	result.SignTTL = parseInt(value("SIGN_TTL"), s.SignTTL)
	result.Proxy = value("PROXY")
	result.DownloadEnabled = parseBool(value("DOWNLOAD_ENABLED"), s.DownloadEnabled)
	result.InsecureTLS = parseBool(value("INSECURE_TLS"), s.InsecureTLS)
	result.TrustSysProxy = parseBool(value("TRUST_SYSTEM_PROXY"), s.TrustSysProxy)
	result.MergeAutoClean = parseBool(value("MERGE_AUTO_CLEAN"), s.MergeAutoClean)
	if raw, ok := values["THEME"]; ok && raw != "" {
		result.Theme = normalizeTheme(raw)
	}
	if raw, ok := values["YOUTUBE_COOKIES_FILE"]; ok && raw != "" {
		result.YouTubeCookiesFile = strings.TrimSpace(raw)
	}
	if secret := value("SIGN_SECRET"); secret != "" {
		if secret == "__generate__" {
			result.SignSecret = randomHex(16)
		} else {
			result.SignSecret = secret
		}
	}
	// 自定义代码原样保存，不 trim：留空表示关掉注入。
	if raw, ok := values["HEAD_CODE"]; ok {
		result.HeadCode = raw
	}
	if raw, ok := values["BODY_CODE"]; ok {
		result.BodyCode = raw
	}
	return result
}

func EditableKeys() []string { return append([]string(nil), editableKeys...) }

func randomHex(size int) string {
	buf := make([]byte, size)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func boolText(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func parseInt(raw string, fallback int) int {
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}

func parseBool(raw string, fallback bool) bool {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return fallback
	}
	return raw == "1" || raw == "true" || raw == "yes" || raw == "on"
}

func env(key, fallback string) string {
	value, ok := os.LookupEnv(key)
	if !ok {
		return fallback
	}
	return strings.TrimSpace(value)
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

// normalizeTheme 只接受三种取值，其它一律回落到 dark。
func normalizeTheme(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "auto", "light":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "dark"
	}
}
