// 通用工具：链接处理、单位格式化、下载签名。
package util

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var linkPattern = regexp.MustCompile(`(?i)https?://[^\s，。！？；、“”‘’（）<>"']+`)

var trackingParams = map[string]bool{
	"spm_id_from": true, "vd_source": true, "share_source": true,
	"share_medium": true, "share_plat": true, "share_session_id": true,
	"share_tag": true, "timestamp": true, "unique_k": true,
	"from_source": true, "scene": true, "is_story_h5": true,
	"share_from_user_hidden": true,
}

func ExtractURL(text string) string {
	raw := strings.TrimSpace(text)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return CleanURL(raw)
	}
	match := linkPattern.FindString(raw)
	if match == "" {
		return ""
	}
	return CleanURL(match)
}

func CleanURL(raw string) string {
	value := strings.TrimRight(strings.TrimSpace(raw), "，。！？；、）】》\"'")
	u, err := url.Parse(value)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return value
	}
	query := url.Values{}
	for key, values := range u.Query() {
		if trackingParams[key] {
			continue
		}
		for _, item := range values {
			query.Add(key, item)
		}
	}
	u.RawQuery = query.Encode()
	u.Fragment = ""
	u.Host = strings.ToLower(u.Host)
	return u.String()
}

func HostOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	return strings.TrimPrefix(host, "www.")
}

func IsPublicURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" || host == "localhost" || host == "127.0.0.1" || host == "::1" || strings.HasSuffix(host, ".local") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return IsPublicIP(ip)
	}
	return true
}

func IsPublicIP(ip net.IP) bool {
	if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	return true
}

func SignURL(secret, platform, rawURL string, ttl int) (string, int64) {
	if ttl < 60 {
		ttl = 60
	}
	expires := time.Now().Unix() + int64(ttl)
	return sign(secret, platform, rawURL, expires), expires
}

func VerifySignature(secret, platform, rawURL string, expires int64, signature string) bool {
	if rawURL == "" || signature == "" || expires < time.Now().Unix() {
		return false
	}
	expected := sign(secret, platform, rawURL, expires)
	return hmac.Equal([]byte(expected), []byte(signature))
}

func sign(secret, platform, rawURL string, expires int64) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(platform + "\n" + rawURL + "\n" + strconv.FormatInt(expires, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

func FormatSize(size int64) string {
	if size <= 0 {
		return ""
	}
	value := float64(size)
	for _, unit := range []string{"B", "KB", "MB", "GB"} {
		if value < 1024 || unit == "GB" {
			if unit == "B" {
				return fmt.Sprintf("%dB", int(value))
			}
			return fmt.Sprintf("%.1f%s", value, unit)
		}
		value /= 1024
	}
	return ""
}

func FormatDuration(seconds int) string {
	if seconds <= 0 {
		return ""
	}
	hours := seconds / 3600
	minutes := (seconds % 3600) / 60
	secs := seconds % 60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, secs)
	}
	return fmt.Sprintf("%d:%02d", minutes, secs)
}

func QualityLabel(height int, note string) string {
	if height > 0 {
		return fmt.Sprintf("%dP", height)
	}
	if strings.TrimSpace(note) != "" {
		return strings.TrimSpace(note)
	}
	return "默认画质"
}
