// 签名下载代理：校验签名、拦内网、逐跳校验跳转、透传 Range。
package download

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"link2media/internal/config"
	"link2media/internal/core"
	"link2media/internal/util"
)

const maxRedirects = 5

var (
	redirectCodes = map[int]bool{301: true, 302: true, 303: true, 307: true, 308: true}
	illegalChars  = regexp.MustCompile(`[\\/:*?"<>|\r\n\t]`)
	asciiOnly     = regexp.MustCompile(`[^\x20-\x7e]`)
	lookupIPAddr  = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return net.DefaultResolver.LookupIPAddr(ctx, host)
	}
)

func HeadersFor(platform string, settings config.Settings) map[string]string {
	headers := map[string]string{}
	switch platform {
	case "bilibili":
		headers = map[string]string{
			"User-Agent": core.DesktopUA, "Referer": "https://www.bilibili.com/",
			"Origin": "https://www.bilibili.com", "Cookie": settings.BilibiliCookie,
		}
	case "douyin":
		headers = map[string]string{
			"User-Agent": core.MobileUA, "Referer": "https://www.iesdouyin.com/",
			"Cookie": settings.DouyinCookie,
		}
	case "xiaohongshu":
		headers = map[string]string{
			"User-Agent": core.DesktopUA, "Referer": "https://www.xiaohongshu.com/",
			"Cookie": settings.XHSCookie,
		}
	case "youtube":
		// yt-dlp 取到的 CDN 地址与导出 Cookie 的浏览器会话绑定，
		// 下载时缺 Cookie 会被源站拒绝，播放器表现为 code 4。
		headers = map[string]string{
			"User-Agent": core.DesktopUA, "Referer": "https://www.youtube.com/",
		}
		if cookie := settings.YouTubeCookie; cookie != "" {
			headers["Cookie"] = cookie
		}
	case "twitter":
		headers = map[string]string{
			"User-Agent": core.DesktopUA, "Referer": "https://x.com/",
		}
	default:
		headers = map[string]string{
			"User-Agent": core.DesktopUA, "Referer": "https://www.google.com/",
		}
	}
	return headers
}

func IsPublicTarget(ctx context.Context, rawURL string) bool {
	if !util.IsPublicURL(rawURL) {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	lookupCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	addresses, err := lookupIPAddr(lookupCtx, host)
	if err != nil || len(addresses) == 0 {
		return false
	}
	for _, address := range addresses {
		if !util.IsPublicIP(address.IP) {
			return false
		}
	}
	return true
}

func SafeFilename(title, platform, quality, ext string) string {
	base := strings.TrimSpace(illegalChars.ReplaceAllString(title, " "))
	base = strings.Join(strings.Fields(base), " ")
	runes := []rune(base)
	if len(runes) > 80 {
		base = string(runes[:80])
	}
	if base == "" {
		base = platform + "视频"
	}
	if quality != "" {
		base += "_" + quality
	}
	if ext == "" {
		ext = "mp4"
	}
	return base + "." + ext
}

func StreamMedia(w http.ResponseWriter, r *http.Request, client *http.Client, settings config.Settings,
	platform, rawURL string, expires int64, signature, filename string, inline bool) error {
	if !util.VerifySignature(settings.SignSecret, platform, rawURL, expires, signature) {
		return fmt.Errorf("下载链接已失效，请重新解析")
	}
	if !IsPublicTarget(r.Context(), rawURL) {
		return fmt.Errorf("该地址不被允许")
	}

	headers := HeadersFor(platform, settings)
	rangeHeader := r.Header.Get("Range")
	// 抖音图片 CDN 的防盗链规则不统一：Referer、Cookie、UA 都可能影响。
	// 403 时把常见组合全试一遍，命中哪个用哪个。
	isDouyinImage := platform == "douyin" && strings.Contains(rawURL, "douyinpic.com")
	var retryVariants []map[string]string
	if isDouyinImage {
		for _, referer := range []string{"https://www.douyin.com/", "https://www.iesdouyin.com/", ""} {
			for _, withCookie := range []bool{false, true} {
				for _, ua := range []string{core.MobileUA, core.DesktopUA} {
					variant := cloneHeaders(headers)
					if referer == "" {
						delete(variant, "Referer")
					} else {
						variant["Referer"] = referer
					}
					if !withCookie {
						delete(variant, "Cookie")
					}
					variant["User-Agent"] = ua
					retryVariants = append(retryVariants, variant)
				}
			}
		}
	}
	target := rawURL
	var upstream *http.Response
	for hop := 0; hop <= maxRedirects; hop++ {
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
		if err != nil {
			return err
		}
		req.Header = headersForRequest(headers, rangeHeader)
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		if !redirectCodes[resp.StatusCode] {
			upstream = resp
			break
		}
		location := resp.Header.Get("Location")
		_ = resp.Body.Close()
		if location == "" {
			return fmt.Errorf("源站跳转地址为空")
		}
		next, err := req.URL.Parse(location)
		if err != nil {
			return fmt.Errorf("源站跳转地址无效")
		}
		if !IsPublicTarget(r.Context(), next.String()) {
			return fmt.Errorf("跳转目标不被允许")
		}
		target = next.String()
	}
	if upstream == nil {
		return fmt.Errorf("源站跳转次数过多")
	}
	defer upstream.Body.Close()
	// 抖音图片 403 时换 Referer 重试。同一个 resp 已 defer 关闭，重试用新请求。
	if upstream.StatusCode == http.StatusForbidden && isDouyinImage {
		for _, variant := range retryVariants {
			req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
			if err != nil {
				continue
			}
			req.Header = headersForRequest(variant, "")
			resp, err := client.Do(req)
			if err != nil {
				continue
			}
			if resp.StatusCode < 400 {
				_ = upstream.Body.Close()
				upstream = resp
				break
			}
			_ = resp.Body.Close()
		}
	}
	if upstream.StatusCode >= 400 {
		return fmt.Errorf("源站返回 %d，可能链接已过期或需要登录", upstream.StatusCode)
	}

	for _, name := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if value := upstream.Header.Get(name); value != "" {
			w.Header().Set(name, value)
		}
	}
	w.Header().Set("Content-Disposition", disposition(filename, inline))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(upstream.StatusCode)
	_, err := io.Copy(w, upstream.Body)
	return err
}

func headersForRequest(headers map[string]string, rangeHeader string) http.Header {
	result := http.Header{}
	for key, value := range headers {
		if value != "" {
			result.Set(key, value)
		}
	}
	if rangeHeader != "" {
		result.Set("Range", rangeHeader)
	}
	return result
}

func disposition(filename string, inline bool) string {
	fallback := asciiOnly.ReplaceAllString(filename, "_")
	if fallback == "" {
		fallback = "download.bin"
	}
	mode := "attachment"
	if inline {
		mode = "inline"
	}
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, mode, fallback, url.PathEscape(filename))
}

func cloneHeaders(src map[string]string) map[string]string {
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
