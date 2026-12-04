package parser

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"link2media/internal/config"
	"link2media/internal/core"
	"link2media/internal/util"
)

type YtDlpParser struct {
	key, name string
	hosts     []string
}

func NewYoutubeParser() *YtDlpParser {
	return &YtDlpParser{key: "youtube", name: "YouTube", hosts: []string{"youtube.com", "youtu.be", "m.youtube.com"}}
}

func NewTwitterParser() *YtDlpParser {
	return &YtDlpParser{key: "twitter", name: "X / Twitter", hosts: []string{"x.com", "twitter.com", "t.co"}}
}

func (p *YtDlpParser) Key() string  { return p.key }
func (p *YtDlpParser) Name() string { return p.name }
func (p *YtDlpParser) Kind() string { return "video" }
func (p *YtDlpParser) NeedsProxy() bool {
	switch p.key {
	case "youtube", "twitter":
		return true
	default:
		return false
	}
}
func (p *YtDlpParser) Hosts() []string { return p.hosts }

type ytInfo struct {
	Title            string           `json:"title"`
	Uploader         string           `json:"uploader"`
	Channel          string           `json:"channel"`
	ChannelThumbnail string           `json:"channel_thumbnail"`
	Thumbnail        string           `json:"thumbnail"`
	Description      string           `json:"description"`
	Duration         float64          `json:"duration"`
	UploadDate       string           `json:"upload_date"`
	URL              string           `json:"url"`
	Ext              string           `json:"ext"`
	Height           int              `json:"height"`
	Formats          []map[string]any `json:"formats"`
}

func (p *YtDlpParser) Parse(ctx context.Context, rawURL string, client *http.Client, settings config.Settings) (*core.ParseResult, error) {
	info, err := p.extract(ctx, rawURL, settings)
	if err != nil {
		return nil, err
	}
	_, ffmpegErr := exec.LookPath("ffmpeg")
	ffmpegReady := ffmpegErr == nil
	items, warning := pickYTItems(info.Formats, settings, ffmpegReady, p.key)
	if len(items) == 0 && info.URL != "" {
		items = []core.MediaItem{{
			URL: info.URL, Kind: "video", Quality: util.QualityLabel(info.Height, ""), Height: info.Height,
			Ext:  firstNonEmpty(info.Ext, "mp4"),
			Size: firstNonZero(info.Formats),
		}}
	}
	if len(items) == 0 {
		hint := "该内容可能仅限登录、地区限制，或需要配置代理"
		if strings.Contains(warning, "ffmpeg") {
			hint = "在服务端安装 ffmpeg 后重试，否则分轨无法合并"
		}
		return nil, core.NewError("没有取到可直接下载的媒体地址", hint, "")
	}

	uploadDate := ""
	if len(info.UploadDate) == 8 {
		uploadDate = info.UploadDate[:4] + "-" + info.UploadDate[4:6] + "-" + info.UploadDate[6:]
	}
	return &core.ParseResult{
		Platform: p.key, PlatformName: p.name, Kind: "video",
		MergeHeights: mergeHeights(info.Formats),
		Title:        info.Title, Author: firstNonEmpty(info.Uploader, info.Channel),
		Avatar: info.ChannelThumbnail, Cover: info.Thumbnail,
		Duration: int(info.Duration), Description: truncate(info.Description, 500),
		SourceURL: rawURL, Items: items,
		Extra: map[string]string{"上传时间": uploadDate}, Warning: warning,
	}, nil
}

func (p *YtDlpParser) extract(ctx context.Context, rawURL string, settings config.Settings) (*ytInfo, error) {
	args := []string{
		"-J", "--no-playlist", "--skip-download",
		"--socket-timeout", strconv.Itoa(settings.RequestTimeout),
		"--retries", "2",
	}
	if settings.Proxy != "" {
		args = append(args, "--proxy", settings.Proxy)
	}
	// YouTube 只认 Netscape 格式的 cookies 文件。后台填的 Cookie 字符串
	// 先转成这个文件，再交给 --cookies；没填字符串时读用户挂载的文件。
	// 容器里没有浏览器，--cookies-from-browser 不可用。
	if p.key == "youtube" || p.key == "douyin" {
		// yt-dlp 的抖音提取器要 cookie jar，--add-header 的 Cookie 头不算数。
		if path := cookiePathFor(p.key, settings); path != "" {
			args = append(args, "--cookies", path)
		}
	} else if cookie := ytCookie(p.key, settings); cookie != "" {
		args = append(args, "--add-header", "Cookie: "+cookie)
	}
	args = append(args, rawURL)

	cmd := exec.CommandContext(ctx, settings.YtDlpBin, args...)
	output, err := cmd.Output()
	if err != nil {
		stderr := ""
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			stderr = string(exitErr.Stderr)
		}
		return nil, translateYtError(err, stderr, settings.Proxy != "")
	}
	var info ytInfo
	if err := json.Unmarshal(output, &info); err != nil {
		return nil, core.NewError("解析服务返回的数据无法识别", "检查 yt-dlp 版本", "")
	}
	return &info, nil
}

// cookiePathFor 返回可供 yt-dlp --cookies 使用的文件路径。
// 后台填的 Cookie 字符串写成 Netscape 文件；否则用用户配置的文件路径。
func cookiePathFor(platform string, settings config.Settings) string {
	isDouyin := platform == "douyin"
	raw := settings.YouTubeCookie
	fallback := settings.YouTubeCookiesFile
	domain := ".youtube.com"
	filename := "youtube-cookies.txt"
	if isDouyin {
		raw = settings.DouyinCookie
		domain = ".douyin.com"
		filename = "douyin-cookies.txt"
	}
	if raw = strings.TrimSpace(raw); raw != "" {
		dir := strings.TrimSpace(settings.DataDir)
		if dir == "" {
			dir = "data"
		}
		path := filepath.Join(dir, filename)
		if err := writeNetscapeCookies(path, raw, domain); err != nil {
			return ""
		}
		return path
	}
	if path := strings.TrimSpace(fallback); path != "" {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

// writeNetscapeCookies 把 "a=1; b=2" 形式的 Cookie 写成 Netscape 格式。
// domain 用 .youtube.com 或 .douyin.com，覆盖主域和各子域。
func writeNetscapeCookies(path, raw, domain string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# Netscape HTTP Cookie File\n")
	// 过期时间必须是未来时间戳。写 0 的话 http.cookiejar 会把所有 Cookie
	// 当成已过期直接丢弃，yt-dlp 一个都读不到。给 10 年，够用了。
	expires := strconv.FormatInt(time.Now().AddDate(10, 0, 0).Unix(), 10)
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, value, ok := strings.Cut(part, "=")
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		if !ok || name == "" {
			continue
		}
		b.WriteString(domain + "\tTRUE\t/\tTRUE\t" + expires + "\t" + name + "\t" + value + "\n")
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

func ytCookie(platform string, settings config.Settings) string {
	switch platform {
	case "bilibili":
		return settings.BilibiliCookie
	case "douyin":
		return settings.DouyinCookie
	case "xiaohongshu":
		return settings.XHSCookie
	case "weibo":
		return settings.WeiboCookie
	default:
		return ""
	}
}

// pickYTItems 只挑浏览器能直接播放的直连格式。
// yt-dlp 的高画质格式多为纯视频轨（acodec=none），另有 HLS/DASH 索引（mhtml/mpd）。
// 本服务不合并分轨，把这些地址返回给前端就是无声视频或播放失败。
func pickYTItems(formats []map[string]any, settings config.Settings, _ bool, platform string) ([]core.MediaItem, string) {
	maxBytes := int64(0)
	if settings.MaxSizeMB > 0 {
		maxBytes = int64(settings.MaxSizeMB) * 1024 * 1024
	}
	candidates := []map[string]any{}
	for _, item := range formats {
		url := str(item["url"])
		if url == "" || !isDirectMedia(item) {
			continue
		}
		if !hasAudio(item) || !hasVideo(item) {
			continue
		}
		height := intVal(item["height"])
		if platform == "douyin" {
			// 抖音部分格式没有 height 字段，按 0 处理，不因此丢弃。
			if height < 0 {
				continue
			}
		} else if height <= 0 {
			continue
		}
		if settings.MaxHeight > 0 && height > settings.MaxHeight {
			continue
		}
		size := firstNonZeroFormat(item)
		if maxBytes > 0 && size > maxBytes {
			continue
		}
		candidates = append(candidates, item)
	}
	if len(candidates) == 0 {
		return nil, "没有同时包含音视频的直连格式"
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return intVal(candidates[i]["height"]) > intVal(candidates[j]["height"])
	})
	items := []core.MediaItem{}
	seen := map[int]bool{}
	for _, item := range candidates {
		height := intVal(item["height"])
		if seen[height] {
			continue
		}
		seen[height] = true
		items = append(items, core.MediaItem{
			URL: str(item["url"]), Kind: "video", Quality: util.QualityLabel(height, str(item["format_note"])),
			Height: height, Ext: firstNonEmpty(str(item["ext"]), "mp4"),
			Size: firstNonZeroFormat(item),
		})
		if len(items) >= 6 {
			break
		}
	}
	return items, ""
}

// isDirectMedia 排除 HLS/DASH 索引和图片等非直连格式。
func isDirectMedia(item map[string]any) bool {
	ext := strings.ToLower(str(item["ext"]))
	if ext == "mhtml" || ext == "mpd" || ext == "m3u8" {
		return false
	}
	protocol := strings.ToLower(str(item["protocol"]))
	if strings.Contains(protocol, "m3u8") || strings.Contains(protocol, "dash") {
		return false
	}
	return true
}

func hasAudio(item map[string]any) bool {
	codec := str(item["acodec"])
	return (codec != "" && codec != "none") || intVal(item["audio_channels"]) > 0
}

func hasVideo(item map[string]any) bool {
	codec := str(item["vcodec"])
	return codec != "" && codec != "none"
}

func firstNonZeroFormat(item map[string]any) int64 {
	if size := int64(intVal(item["filesize"])); size > 0 {
		return size
	}
	return int64(intVal(item["filesize_approx"]))
}

func firstNonZero(formats []map[string]any) int64 {
	for _, item := range formats {
		if size := firstNonZeroFormat(item); size > 0 {
			return size
		}
	}
	return 0
}

func translateYtError(err error, stderr string, hasProxy bool) error {
	text := strings.ToLower(err.Error() + " " + stderr)
	needProxy := strings.Contains(text, "timed out") || strings.Contains(text, "connection") ||
		strings.Contains(text, "unable to download") || strings.Contains(text, "failed to resolve") ||
		strings.Contains(text, "getaddrinfo")
	if needProxy && !hasProxy {
		return core.NewError("该平台在当前网络下无法直连", "在 .env 里配置 PROXY（例如 http://127.0.0.1:7890）后重启服务", "need_proxy")
	}
	if strings.Contains(text, "not a bot") || strings.Contains(text, "cookies-from-browser") {
		return core.NewError("代理 IP 被 YouTube 判定为机器人", "换一个干净的代理出口；或把浏览器导出的 cookies.txt 放进 /app/data 并在后台填写路径", "youtube_cookies")
	}
	if strings.Contains(text, "private") || strings.Contains(text, "login") || strings.Contains(text, "sign in") {
		return core.NewError("该内容需要登录或为私密内容", "配置对应平台的 Cookie 后重试", "")
	}
	if strings.Contains(text, "removed") || strings.Contains(text, "unavailable") {
		return core.NewError("内容已被删除或在当前地区不可用", "", "")
	}
	if strings.Contains(text, "unsupported url") {
		return core.NewError("这个链接暂不支持", "请确认是视频详情页链接", "")
	}
	// 兜底：把 yt-dlp 的原始 stderr 带出来，否则只剩 "exit status 1" 没法排查。
	message := strings.TrimSpace(stderr)
	if message == "" {
		message = strings.TrimSpace(err.Error())
	}
	if lines := strings.Split(message, "\n"); len(lines) > 3 {
		message = strings.Join(lines[len(lines)-3:], " ")
	}
	message = strings.TrimSpace(message)
	if len(message) > 200 {
		message = message[len(message)-200:]
	}
	return core.NewError("解析失败："+message, "如果是网络问题，检查 PROXY 配置；其余情况可稍后重试", "")
}

// mergeHeights 收集所有视频轨的画质档位，供服务端合并使用。
// 这些轨通常没有音频，不能直接播放，但和音轨合并后就是高画质。
func mergeHeights(formats []map[string]any) []int {
	seen := map[int]bool{}
	heights := []int{}
	for _, item := range formats {
		if !hasVideo(item) || !isDirectMedia(item) {
			continue
		}
		h := intVal(item["height"])
		if h < 480 || seen[h] {
			continue
		}
		seen[h] = true
		heights = append(heights, h)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(heights)))
	if len(heights) > 6 {
		heights = heights[:6]
	}
	return heights
}
