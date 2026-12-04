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

const maxRedirects = 10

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
	// 抖音图片 CDN 的 Referer 要求不统一，403 时换着试。
	// 登录 Cookie 发给图片 CDN 没意义，去掉。
	isDouyinImage := platform == "douyin" && strings.Contains(rawURL, "douyinpic.com")
	// 抖音图片签名只对路径+参数生效，不含域名。某节点连不上时换其它节点。
	targets := []string{rawURL}
	if isDouyinImage {
		targets = douyinNodeVariants(rawURL)
	}
	var retryVariants []map[string]string
	if isDouyinImage {
		for _, referer := range []string{"https://www.douyin.com/", "https://www.iesdouyin.com/", ""} {
			variant := cloneHeaders(headers)
			delete(variant, "Cookie")
			if referer == "" {
				delete(variant, "Referer")
			} else {
				variant["Referer"] = referer
			}
			retryVariants = append(retryVariants, variant)
		}
	}
	target := targets[0]
	targetIndex := 0
	var upstream *http.Response
	for hop := 0; hop <= maxRedirects; hop++ {
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
		if err != nil {
			return err
		}
		req.Header = headersForRequest(headers, rangeHeader)
		// 网络错误（TLS 握手超时、连接重置）重试几次。抖音 CDN 节点偶发连不上。
		resp, err := doWithRetry(client, req, 2)
		if err != nil && len(targets) > 1 {
			// 当前节点连不上，换下一个节点重试整轮。
			_ = resp
			targetIndex++
			if targetIndex < len(targets) {
				target = targets[targetIndex]
				continue
			}
			return err
		}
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
	if upstream.StatusCode == http.StatusForbidden && len(targets) > 1 {
		for _, nextTarget := range targets[1:] {
			retryHeaders := cloneHeaders(headers)
			delete(retryHeaders, "Cookie")
			req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, nextTarget, nil)
			if err != nil {
				continue
			}
			req.Header = headersForRequest(retryHeaders, "")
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

// doWithRetry 对网络层错误重试。响应已收到（含 4xx/5xx）不重试。
func doWithRetry(client *http.Client, req *http.Request, attempts int) (*http.Response, error) {
	var lastErr error
	for i := 0; i < attempts; i++ {
		if i > 0 {
			select {
			case <-req.Context().Done():
				return nil, req.Context().Err()
			case <-time.After(time.Duration(i) * 300 * time.Millisecond):
			}
		}
		// 每次重试要重建 body（GET 无 body，但 hdr 保持不变）。
		clone := req.Clone(req.Context())
		resp, err := client.Do(clone)
		if err == nil {
			return resp, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

// douyinNodeVariants 生成抖音图片 CDN 的节点候选。
// p26-sign.douyinpic.com → p3-sign / p9-sign / p11-sign，签名对路径生效，换域名通常仍可访问。
func douyinNodeVariants(rawURL string) []string {
	result := []string{rawURL}
	nodePattern := regexp.MustCompile(`([0-9]+)-sign\.douyinpic\.com`)
	loc := nodePattern.FindStringIndex(rawURL)
	if loc == nil {
		return result
	}
	for _, node := range []string{"p3", "p9", "p11", "p26"} {
		candidate := rawURL[:loc[0]] + node + "-sign.douyinpic.com" + rawURL[loc[1]:]
		if candidate != rawURL {
			result = append(result, candidate)
		}
	}
	return result
}
