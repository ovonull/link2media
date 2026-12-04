// HTTP 服务：解析接口 + 静态页面 + 管理后台。
package server

import (
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/proxy"

	"link2media/internal/admin"
	"link2media/internal/config"
	"link2media/internal/core"
	"link2media/internal/download"
	"link2media/internal/merge"
	"link2media/internal/parser"
	"link2media/internal/service"
)

type Handler struct {
	mu             sync.RWMutex
	settings       config.Settings
	parseClient    *http.Client
	downloadClient *http.Client
	merger         *merge.Manager
	started        time.Time
	requests       atomic.Int64
	mux            http.Handler
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.requests.Add(1)
	h.mux.ServeHTTP(w, r)
}

func NewClients(settings config.Settings) (*http.Client, *http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if settings.Proxy != "" {
		parsed, err := url.Parse(settings.Proxy)
		if err != nil {
			return nil, nil, fmt.Errorf("PROXY 配置无效：%w", err)
		}
		if parsed.Scheme == "socks5" || parsed.Scheme == "socks5h" {
			dialer, err := proxy.SOCKS5("tcp", parsed.Host, nil, proxy.Direct)
			if err != nil {
				return nil, nil, fmt.Errorf("SOCKS5 代理配置无效：%w", err)
			}
			transport.Proxy = nil
			if contextDialer, ok := dialer.(proxy.ContextDialer); ok {
				transport.DialContext = contextDialer.DialContext
			} else {
				transport.Dial = dialer.Dial
			}
		} else {
			transport.Proxy = http.ProxyURL(parsed)
		}
	} else if settings.TrustSysProxy {
		transport.Proxy = http.ProxyFromEnvironment
	} else {
		transport.Proxy = nil
	}
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: settings.InsecureTLS}

	parseClient := &http.Client{
		Transport: transport,
		Timeout:   time.Duration(settings.RequestTimeout) * time.Second,
	}
	downloadClient := *parseClient
	downloadClient.Timeout = 0
	downloadClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return parseClient, &downloadClient, nil
}

func NewHandler(settings config.Settings, parseClient, downloadClient *http.Client) *Handler {
	h := &Handler{
		settings: settings, parseClient: parseClient, downloadClient: downloadClient,
		merger:  merge.NewManager(settings),
		started: time.Now(),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/config", h.config)
	mux.HandleFunc("POST /api/parse", h.parse)
	mux.HandleFunc("GET /api/download", h.download)
	mux.HandleFunc("POST /api/merge", h.startMerge)
	mux.HandleFunc("GET /api/merge/status", h.mergeStatus)
	mux.HandleFunc("GET /api/merge/file", h.mergeFile)
	mux.HandleFunc("POST /api/admin/login", h.login)
	mux.HandleFunc("POST /api/admin/logout", h.logout)
	mux.HandleFunc("GET /api/admin/config", h.withAuth(h.adminConfig))
	mux.HandleFunc("POST /api/admin/config", h.withAuth(h.saveAdminConfig))
	mux.HandleFunc("GET /api/admin/status", h.withAuth(h.adminStatus))
	mux.HandleFunc("GET /api/admin/merge/stats", h.withAuth(h.adminMergeStats))
	mux.HandleFunc("POST /api/admin/merge/purge", h.withAuth(h.adminMergePurge))
	mux.HandleFunc("GET /admin", h.adminPage)
	mux.Handle("GET /static/", http.StripPrefix("/static/", noCacheFiles(http.Dir(settings.WebDir))))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		h.publicPage(w, r)
	})
	h.mux = mux
	return h
}

// publicPage 输出首页，并把后台配置的自定义代码插进 <head> / </body>。
func (h *Handler) publicPage(w http.ResponseWriter, r *http.Request) {
	settings, _, _ := h.snapshot()
	data, err := os.ReadFile(filepath.Join(settings.WebDir, "index.html"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// 配置随时可能改，别让浏览器缓存住旧代码。
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = io.WriteString(w, injectCode(string(data), settings.HeadCode, settings.BodyCode))
}

// injectCode 把代码挂在闭合标签之前。标签找不到就原样返回，不猜位置。
func injectCode(page, headCode, bodyCode string) string {
	if headCode != "" {
		page = insertBefore(page, "</head>", headCode)
	}
	if bodyCode != "" {
		page = insertBefore(page, "</body>", bodyCode)
	}
	return page
}

func insertBefore(page, tag, code string) string {
	index := indexFoldASCII(page, tag)
	if index < 0 {
		return page
	}
	return page[:index] + code + "\n" + page[index:]
}

// indexFoldASCII 按 ASCII 规则忽略大小写查找子串，避免把整页转小写后位置错位。
func indexFoldASCII(s, lowerSub string) int {
	for i := 0; i+len(lowerSub) <= len(s); i++ {
		matched := true
		for j := 0; j < len(lowerSub); j++ {
			c := s[i+j]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != lowerSub[j] {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}

func (h *Handler) snapshot() (config.Settings, *http.Client, *http.Client) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.settings, h.parseClient, h.downloadClient
}

func (h *Handler) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		settings, _, _ := h.snapshot()
		cookie, err := r.Cookie(admin.CookieName)
		if err != nil || !admin.ValidToken(settings.AdminSecret, cookie.Value) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"success": false, "message": "未通过身份验证",
			})
			return
		}
		next(w, r)
	}
}

func (h *Handler) config(w http.ResponseWriter, r *http.Request) {
	settings, _, _ := h.snapshot()
	platforms := []map[string]any{}
	for _, item := range parser.All() {
		platforms = append(platforms, map[string]any{
			"key": item.Key(), "name": item.Name(), "kind": item.Kind(),
			"needs_proxy": item.NeedsProxy(), "enabled": settings.Platforms[item.Key()],
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"data": map[string]any{
			"platforms": platforms,
			"limits": map[string]any{
				"max_size_mb":       settings.MaxSizeMB,
				"max_duration_text": durationText(settings.MaxDurationSec),
				"max_images":        settings.MaxImages,
				"max_height":        settings.MaxHeight,
			},
			"download_enabled": settings.DownloadEnabled,
			"merge_enabled":    h.merger != nil && ffmpegAvailable(),
			"proxy_configured": settings.Proxy != "",
			"admin_enabled":    strings.TrimSpace(settings.AdminPassword) != "",
			"theme":            settings.Theme,
		},
	})
}

func (h *Handler) parse(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Text string `json:"text"`
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, 8192))
	if err := decoder.Decode(&payload); err != nil || payload.Text == "" || len(payload.Text) > 2000 {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false, "code": "invalid_url",
			"message": "没有识别到链接", "hint": "粘贴视频页地址，或直接粘贴 App 里复制的整段分享文案",
		})
		return
	}
	settings, parseClient, _ := h.snapshot()
	data, err := service.ParseInput(r.Context(), payload.Text, parseClient, settings)
	if err != nil {
		if platformError, ok := err.(*core.PlatformError); ok {
			writeJSON(w, http.StatusOK, map[string]any{
				"success": false, "code": platformError.Code,
				"message": platformError.Message, "hint": platformError.Hint,
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false, "code": "internal_error",
			"message": "服务端异常：" + err.Error(), "hint": "查看服务端日志定位原因",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": data})
}

func (h *Handler) download(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	platform := query.Get("platform")
	rawURL := query.Get("url")
	expires, err := strconv.ParseInt(query.Get("expires"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"success": false, "message": "下载链接已失效，请重新解析"})
		return
	}
	signature := query.Get("sign")
	name := query.Get("name")
	quality := query.Get("quality")
	inline, _ := strconv.ParseBool(query.Get("inline"))
	filename := name
	if filename == "" {
		filename = download.SafeFilename("", platform, quality, "mp4")
	}
	settings, _, downloadClient := h.snapshot()
	if err := download.StreamMedia(w, r, downloadClient, settings, platform, rawURL, expires, signature, filename, inline); err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"success": false, "message": err.Error()})
	}
}

func (h *Handler) adminPage(w http.ResponseWriter, r *http.Request) {
	settings, _, _ := h.snapshot()
	http.ServeFile(w, r, filepath.Join(settings.WebDir, "admin.html"))
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "message": "请求体格式错误"})
		return
	}
	settings, _, _ := h.snapshot()
	if strings.TrimSpace(settings.AdminPassword) == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"success": false,
			"message": "管理后台未启用",
			"hint":    "未读取到 ADMIN_PASSWORD。二进制版需 .env 位于工作目录或可执行文件同级；容器版需经 environment 注入。修改后需重启。",
		})
		return
	}
	if subtle.ConstantTimeCompare([]byte(payload.Password), []byte(settings.AdminPassword)) != 1 {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"success": false, "message": "管理密码错误"})
		return
	}
	token, expires := admin.LoginToken(settings.AdminSecret, 12*time.Hour)
	http.SetCookie(w, &http.Cookie{
		Name: admin.CookieName, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Expires: time.Unix(expires, 0),
	})
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: admin.CookieName, Value: "", Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *Handler) adminConfig(w http.ResponseWriter, r *http.Request) {
	settings, _, _ := h.snapshot()
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": admin.MaskedConfig(settings)})
}

func (h *Handler) saveAdminConfig(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Values map[string]string `json:"values"`
		Clear  map[string]bool   `json:"clear"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "message": "请求体格式错误"})
		return
	}
	h.mu.Lock()
	next := h.settings.ApplyEditable(payload.Values, payload.Clear)
	parseClient, downloadClient, err := NewClients(next)
	if err == nil {
		err = admin.Save(next.ConfigPath(), next.EditableValues())
	}
	if err == nil {
		h.settings = next
		h.parseClient = parseClient
		h.downloadClient = downloadClient
		h.merger.UpdateSettings(next)
	}
	h.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "message": "配置已应用"})
}

func (h *Handler) adminStatus(w http.ResponseWriter, r *http.Request) {
	settings, _, _ := h.snapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"data": map[string]any{
			"uptime_sec":   int(time.Since(h.started).Seconds()),
			"requests":     h.requests.Load(),
			"goroutines":   runtime.NumGoroutine(),
			"go_version":   runtime.Version(),
			"yt_dlp_bin":   settings.YtDlpBin,
			"platforms_on": len(settings.Platforms),
		},
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func durationText(seconds int) string {
	if seconds == 0 {
		return "不限"
	}
	if seconds%60 == 0 {
		return fmt.Sprintf("%d 分钟", seconds/60)
	}
	return fmt.Sprintf("%d 秒", seconds)
}

// ffmpegAvailable reports whether ffmpeg is on PATH. yt-dlp needs it to
// merge the separate YouTube video/audio tracks.
func ffmpegAvailable() bool {
	_, err := exec.LookPath("ffmpeg")
	return err == nil
}

// noCacheFiles 让静态资源每次都回源校验，避免浏览器缓存旧版 JS/CSS。
// 服务本身很轻，这点开销可以忽略。
func noCacheFiles(root http.FileSystem) http.Handler {
	fileServer := http.FileServer(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache, must-revalidate")
		fileServer.ServeHTTP(w, r)
	})
}
