package parser

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"link2media/internal/config"
	"link2media/internal/core"
)

const xhsStateMark = "__INITIAL_STATE__"

var (
	xhsNotePattern = regexp.MustCompile(`/(?:explore|discovery/item)/([0-9a-f]{16,})`)
	xhsCoverPattern = regexp.MustCompile(`(?i)<meta[^>]+property=["']og:image["'][^>]+content=["']([^"']+)`)
)

type XiaohongshuParser struct{}

func NewXiaohongshuParser() *XiaohongshuParser { return &XiaohongshuParser{} }

func (p *XiaohongshuParser) Key() string      { return "xiaohongshu" }
func (p *XiaohongshuParser) Name() string     { return "小红书" }
func (p *XiaohongshuParser) Kind() string     { return "video" }
func (p *XiaohongshuParser) NeedsProxy() bool { return false }
func (p *XiaohongshuParser) Hosts() []string  { return []string{"xiaohongshu.com"} }

func (p *XiaohongshuParser) Parse(ctx context.Context, rawURL string, client *http.Client, settings config.Settings) (*core.ParseResult, error) {
	data, _, finalURL, err := fetchBytes(ctx, client, rawURL, xhsHeaders(settings))
	if err != nil {
		return nil, core.NewError("小红书页面请求失败："+err.Error(), "检查网络或 Cookie", "")
	}
	html := string(data)
	if finalURL == "" {
		finalURL = rawURL
	}
	if strings.Contains(finalURL, "/404") || strings.Contains(html, "你访问的页面不见了") {
		return nil, core.NewError("小红书拒绝了这次访问", "未登录访问笔记页会被直接跳到 404；请配置 XHS_COOKIE 后重试，并确认笔记是公开的", "note_unavailable")
	}
	noteID := xhsNoteID(finalURL)
	if noteID == "" {
		noteID = xhsNoteID(rawURL)
	}
	note := pickXHSNote(loadXHSState(html), noteID)
	if note != nil {
		return buildXHSResult(note, noteID, finalURL, settings)
	}
	return xhsFallback(html, noteID, finalURL)
}

func xhsHeaders(settings config.Settings) map[string]string {
	return map[string]string{
		"User-Agent":      core.DesktopUA,
		"Referer":         "https://www.xiaohongshu.com/",
		"Accept-Language": "zh-CN,zh;q=0.9",
		"Cookie":          settings.XHSCookie,
	}
}

func xhsNoteID(rawURL string) string {
	if match := xhsNotePattern.FindStringSubmatch(rawURL); len(match) > 1 {
		return match[1]
	}
	return ""
}

func loadXHSState(html string) map[string]any {
	index := strings.Index(html, xhsStateMark)
	if index < 0 {
		return nil
	}
	brace := strings.Index(html[index:], "{")
	if brace < 0 {
		return nil
	}
	snippet := html[index+brace:]
	if end := strings.Index(snippet, "</script>"); end > 0 {
		snippet = snippet[:end]
	}
	snippet = strings.ReplaceAll(snippet, "undefined", "null")
	snippet = strings.TrimRight(strings.TrimSpace(snippet), ";")
	value, err := decodeOne(snippet)
	if err != nil {
		return nil
	}
	if node, ok := value.(map[string]any); ok {
		return node
	}
	return nil
}

func pickXHSNote(state map[string]any, noteID string) map[string]any {
	if state == nil {
		return nil
	}
	root := mapOf(state["note"])
	detailMap := mapOf(root["noteDetailMap"])
	if noteID != "" {
		if entry, ok := detailMap[noteID].(map[string]any); ok {
			if note := mapOf(entry["note"]); len(note) > 0 {
				return note
			}
		}
	}
	for _, entry := range detailMap {
		if note := mapOf(mapOf(entry)["note"]); len(note) > 0 {
			return note
		}
	}
	if note, ok := root["noteDetail"].(map[string]any); ok {
		return note
	}
	return nil
}

func buildXHSResult(note map[string]any, noteID, sourceURL string, settings config.Settings) (*core.ParseResult, error) {
	video := mapOf(note["video"])
	images := listOf(note["imageList"])
	user := mapOf(note["user"])

	items := []core.MediaItem{}
	kind := "video"
	if url := xhsVideoURL(note); url != "" {
		items = append(items, core.MediaItem{URL: url, Kind: "video", Quality: "原画", Ext: "mp4"})
	} else if len(images) > 0 {
		kind = "images"
		picked := images
		if settings.MaxImages > 0 && len(picked) > settings.MaxImages {
			picked = picked[:settings.MaxImages]
		}
		for index, image := range picked {
			imageMap := mapOf(image)
			url := str(imageMap["urlDefault"])
			if url == "" && len(listOf(imageMap["infoList"])) > 0 {
				url = str(listOf(imageMap["infoList"])[0])
			}
			if url == "" {
				continue
			}
			items = append(items, core.MediaItem{
				URL: url, Kind: "image", Quality: "原图", Ext: "jpg",
				Note: fmt.Sprintf("第 %d 张", index+1),
			})
		}
	}
	if len(items) == 0 {
		return nil, core.NewError("笔记里没有可下载的媒体，可能被登录墙拦住了", "配置 XHS_COOKIE 后重试，或在浏览器里登录一次再复制 Cookie", "")
	}

	duration := intVal(mapOf(video["capa"])["duration"])
	extra := map[string]string{}
	if noteID != "" {
		extra["笔记号"] = noteID
	}
	title := strings.TrimSpace(str(note["title"]))
	if title == "" {
		title = "小红书笔记"
	}
	return &core.ParseResult{
		Platform: "xiaohongshu", PlatformName: "小红书", Kind: kind,
		Title: title, Author: strings.TrimSpace(str(user["nickname"])),
		Avatar: str(user["avatar"]), Cover: xhsCover(note), Duration: duration,
		Description: truncate(str(note["desc"]), 500), SourceURL: sourceURL,
		Items: items, Extra: extra,
	}, nil
}

func xhsVideoURL(note map[string]any) string {
	media := mapOf(mapOf(note["video"])["media"])
	for _, codec := range []string{"h264", "h265", "av1"} {
		for _, stream := range listOf(media[codec]) {
			item := mapOf(stream)
			url := str(item["masterUrl"])
			if url == "" && len(listOf(item["backupUrls"])) > 0 {
				url = str(listOf(item["backupUrls"])[0])
			}
			if url != "" {
				return url
			}
		}
	}
	key := str(mapOf(mapOf(note["video"])["consumer"])["originVideoKey"])
	if key != "" {
		return "https://sns-video-bd.xhscdn.com/" + key
	}
	return ""
}

func xhsCover(note map[string]any) string {
	images := listOf(note["imageList"])
	if len(images) > 0 {
		return str(mapOf(images[0])["urlDefault"])
	}
	return str(mapOf(mapOf(note["video"])["image"])["thumbnailUrl"])
}

func xhsFallback(html, noteID, sourceURL string) (*core.ParseResult, error) {
	title := pickTitleFromHTML(html)
	cover := ""
	if match := xhsCoverPattern.FindStringSubmatch(html); len(match) > 1 {
		cover = match[1]
	}
	if title == "" && cover == "" {
		return nil, core.NewError("小红书返回了登录墙，没能读到笔记内容", "配置 XHS_COOKIE 后重试；也可以先用浏览器打开确认笔记是否公开", "")
	}
	if strings.Contains(title, "登录") {
		return nil, core.NewError("小红书要求登录后才能查看这条笔记", "配置 XHS_COOKIE 后重试，Cookie 在小红书网页版登录后从开发者工具里复制", "login_required")
	}
	title = regexp.MustCompile(`\s*[-–—]\s*小红书.*$`).ReplaceAllString(title, "")
	if title == "" {
		title = "小红书笔记"
	}
	extra := map[string]string{}
	if noteID != "" {
		extra["笔记号"] = noteID
	}
	return &core.ParseResult{
		Platform: "xiaohongshu", PlatformName: "小红书", Kind: "title",
		Title: title, Cover: cover, SourceURL: sourceURL, Extra: extra,
		Warning: "未取到媒体地址，只拿到标题与封面；配置 XHS_COOKIE 可提升成功率",
	}, nil
}
