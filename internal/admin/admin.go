// 管理端会话与配置落盘。
package admin

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"link2media/internal/config"
)

const CookieName = "l2m_admin"

var cookieFields = map[string]string{
	"BILIBILI_COOKIE": "has_bilibili_cookie",
	"DOUYIN_COOKIE":   "has_douyin_cookie",
	"XHS_COOKIE":      "has_xhs_cookie",
	"WEIBO_COOKIE":    "has_weibo_cookie",
	"ZHIHU_COOKIE":    "has_zhihu_cookie",
	"YOUTUBE_COOKIE":  "has_youtube_cookie",
}

func LoginToken(secret string, ttl time.Duration) (string, int64) {
	expires := time.Now().Add(ttl).Unix()
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte("admin:" + strconv.FormatInt(expires, 10)))
	return strconv.FormatInt(expires, 10) + "." + hex.EncodeToString(mac.Sum(nil)), expires
}

func ValidToken(secret, token string) bool {
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return false
	}
	expires, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || expires < time.Now().Unix() {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte("admin:" + strconv.FormatInt(expires, 10)))
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(parts[1]))
}

func MaskedConfig(settings config.Settings) map[string]any {
	values := settings.EditableValues()
	flags := map[string]bool{}
	for key, flag := range cookieFields {
		flags[flag] = values[key] != ""
		values[key] = ""
	}
	flags["has_sign_secret"] = values["SIGN_SECRET"] != ""
	values["SIGN_SECRET"] = ""
	flags["admin_password_set"] = settings.AdminPassword != ""
	return map[string]any{"values": values, "flags": flags}
}

func Save(path string, values map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("创建配置目录失败：%w", err)
	}
	data, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		return fmt.Errorf("保存配置失败：%w", err)
	}
	return nil
}
