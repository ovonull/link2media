package parser

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"sort"
	"strconv"
	"strings"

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

func (p *YtDlpParser) Key() string      { return p.key }
func (p *YtDlpParser) Name() string     { return p.name }
func (p *YtDlpParser) Kind() string     { return "video" }
func (p *YtDlpParser) NeedsProxy() bool { return true }
func (p *YtDlpParser) Hosts() []string  { return p.hosts }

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
	items, warning := pickYTItems(info.Formats, settings, ffmpegReady)
	if len(items) == 0 && info.URL != "" {
		items = []core.MediaItem{{
			URL: info.URL, Quality: util.QualityLabel(info.Height, ""), Height: info.Height,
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
		Title: info.Title, Author: firstNonEmpty(info.Uploader, info.Channel),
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
		"--retries", "2", "--proxy", settings.Proxy,
	}
	if cookie := ytCookie(p.key, settings); cookie != "" {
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

func pickYTItems(formats []map[string]any, settings config.Settings, ffmpegReady bool) ([]core.MediaItem, string) {
	maxBytes := int64(0)
	if settings.MaxSizeMB > 0 {
		maxBytes = int64(settings.MaxSizeMB) * 1024 * 1024
	}
	candidates := []map[string]any{}
	for _, item := range formats {
		url := str(item["url"])
		if url == "" {
			continue
		}
		height := intVal(item["height"])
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
		return nil, ""
	}
	if !ffmpegReady {
		merged := []map[string]any{}
		for _, item := range candidates {
			if hasAudio(item) && hasVideo(item) {
				merged = append(merged, item)
			}
		}
		if len(merged) == 0 {
			return nil, "服务端未安装 ffmpeg，无法合并音视频分轨"
		}
		candidates = merged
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
			URL: str(item["url"]), Quality: util.QualityLabel(height, str(item["format_note"])),
			Height: height, Ext: firstNonEmpty(str(item["ext"]), "mp4"),
			Size: firstNonZeroFormat(item),
		})
		if len(items) >= 6 {
			break
		}
	}
	return items, ""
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
	if strings.Contains(text, "private") || strings.Contains(text, "login") || strings.Contains(text, "sign in") {
		return core.NewError("该内容需要登录或为私密内容", "配置对应平台的 Cookie 后重试", "")
	}
	if strings.Contains(text, "removed") || strings.Contains(text, "unavailable") {
		return core.NewError("内容已被删除或在当前地区不可用", "", "")
	}
	if strings.Contains(text, "unsupported url") {
		return core.NewError("这个链接暂不支持", "请确认是视频详情页链接", "")
	}
	message := strings.SplitN(strings.TrimSpace(err.Error()), "\n", 2)[0]
	if len(message) > 160 {
		message = message[:160]
	}
	return core.NewError("解析失败："+message, "如果是网络问题，检查 PROXY 配置；其余情况可稍后重试", "")
}
