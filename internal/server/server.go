// HTTP 服务：三个接口 + 静态页面。
package server

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/net/proxy"

	"link2media/internal/config"
	"link2media/internal/core"
	"link2media/internal/download"
	"link2media/internal/parser"
	"link2media/internal/service"
)

type Handler struct {
	settings       config.Settings
	parseClient    *http.Client
	downloadClient *http.Client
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

func NewHandler(settings config.Settings, parseClient, downloadClient *http.Client) http.Handler {
	h := &Handler{settings: settings, parseClient: parseClient, downloadClient: downloadClient}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/config", h.config)
	mux.HandleFunc("POST /api/parse", h.parse)
	mux.HandleFunc("GET /api/download", h.download)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.Dir(settings.WebDir))))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(settings.WebDir, "index.html"))
	})
	return mux
}

func (h *Handler) config(w http.ResponseWriter, r *http.Request) {
	platforms := []map[string]any{}
	for _, item := range parser.All() {
		platforms = append(platforms, map[string]any{
			"key": item.Key(), "name": item.Name(), "kind": item.Kind(),
			"needs_proxy": item.NeedsProxy(), "enabled": h.settings.Platforms[item.Key()],
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"data": map[string]any{
			"platforms": platforms,
			"limits": map[string]any{
				"max_size_mb": h.settings.MaxSizeMB,
				"max_duration_text": durationText(h.settings.MaxDurationSec),
				"max_images": h.settings.MaxImages,
				"max_height": h.settings.MaxHeight,
			},
			"download_enabled": h.settings.DownloadEnabled,
			"proxy_configured": h.settings.Proxy != "",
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
	data, err := service.ParseInput(r.Context(), payload.Text, h.parseClient, h.settings)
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
	if err := download.StreamMedia(w, r, h.downloadClient, h.settings, platform, rawURL, expires, signature, filename, inline); err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"success": false, "message": err.Error()})
	}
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
