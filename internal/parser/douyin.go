package parser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"link2media/internal/config"
	"link2media/internal/core"
)

const (
	douyinRouterMark = "window._ROUTER_DATA"
	douyinSharePage  = "https://www.iesdouyin.com/share/video/%s/"
	douyinDetailAPI  = "https://www.iesdouyin.com/web/api/v2/aweme/iteminfo/"
)

var awemePatterns = []*regexp.Regexp{
	regexp.MustCompile(`/share/note/(\d{15,25})`),
	regexp.MustCompile(`/note/(\d{15,25})`),
	regexp.MustCompile(`/video/(\d{15,25})`),
	regexp.MustCompile(`/share/video/(\d{15,25})`),
	regexp.MustCompile(`[?&]modal_id=(\d{15,25})`),
	regexp.MustCompile(`[?&]aweme_id=(\d{15,25})`),
}

type DouyinParser struct{}

func NewDouyinParser() *DouyinParser { return &DouyinParser{} }

func (p *DouyinParser) Key() string      { return "douyin" }
func (p *DouyinParser) Name() string     { return "抖音" }
func (p *DouyinParser) Kind() string     { return "video" }
func (p *DouyinParser) NeedsProxy() bool { return false }
func (p *DouyinParser) Hosts() []string  { return []string{"douyin.com", "iesdouyin.com"} }

func (p *DouyinParser) Parse(ctx context.Context, rawURL string, client *http.Client, settings config.Settings) (*core.ParseResult, error) {
	awemeID := p.resolveAwemeID(ctx, rawURL, client, settings)
	if awemeID == "" {
		return nil, core.NewError("没有从链接里识别到视频编号", "请复制抖音 App 里的分享链接，或直接粘贴 www.douyin.com/video/ 开头的地址", "")
	}
	item := p.fetchRouterData(ctx, awemeID, client, settings, 3)
	if item == nil {
		item = p.fetchDetailAPI(ctx, awemeID, client, settings)
	}
	if item == nil {
		return nil, core.NewError("抖音没有返回可用的视频数据", "可能是作品已删除、设为私密，或触发了风控；配置 DOUYIN_COOKIE 后成功率更高", "")
	}
	return buildDouyinResult(item, awemeID, rawURL, settings)
}

func (p *DouyinParser) resolveAwemeID(ctx context.Context, rawURL string, client *http.Client, settings config.Settings) string {
	if found := idFromText(rawURL); found != "" {
		return found
	}
	data, _, finalURL, err := fetchBytes(ctx, client, rawURL, map[string]string{"User-Agent": core.MobileUA})
	if err != nil {
		return ""
	}
	if found := idFromText(finalURL); found != "" {
		return found
	}
	preview := string(data)
	if len(preview) > 2000 {
		preview = preview[:2000]
	}
	return idFromText(preview)
}

func idFromText(text string) string {
	for _, pattern := range awemePatterns {
		if match := pattern.FindStringSubmatch(text); len(match) > 1 {
			return match[1]
		}
	}
	return ""
}

func (p *DouyinParser) fetchRouterData(ctx context.Context, awemeID string, client *http.Client, settings config.Settings, attempts int) map[string]any {
	for index := 0; index < attempts; index++ {
		if index > 0 {
			select {
			case <-time.After(400 * time.Millisecond):
			case <-ctx.Done():
				return nil
			}
		}
		data, _, _, err := fetchBytes(ctx, client, fmt.Sprintf(douyinSharePage, awemeID), douyinHeaders(settings))
		if err != nil {
			continue
		}
		html := string(data)
		start := strings.Index(html, douyinRouterMark)
		if start < 0 {
			continue
		}
		brace := strings.Index(html[start:], "{")
		if brace < 0 {
			continue
		}
		value, err := decodeOne(html[start+brace:])
		if err != nil {
			continue
		}
		if item := findDouyinItem(value); item != nil {
			return item
		}
	}
	return nil
}

func findDouyinItem(node any) map[string]any {
	switch value := node.(type) {
	case map[string]any:
		if str(value["aweme_id"]) != "" && hasDouyinMedia(value) {
			return value
		}
		for _, child := range value {
			if found := findDouyinItem(child); found != nil {
				return found
			}
		}
	case []any:
		for _, child := range value {
			if found := findDouyinItem(child); found != nil {
				return found
			}
		}
	}
	return nil
}

func hasDouyinMedia(node map[string]any) bool {
	for _, key := range []string{"video", "images", "image_infos", "image_post_info"} {
		if node[key] != nil {
			return true
		}
	}
	return false
}

func (p *DouyinParser) fetchDetailAPI(ctx context.Context, awemeID string, client *http.Client, settings config.Settings) map[string]any {
	data, _, _, err := fetchBytes(ctx, client, douyinDetailAPI+"?item_ids="+awemeID, douyinHeaders(settings))
	if err != nil {
		return nil
	}
	var payload struct {
		ItemList []map[string]any `json:"item_list"`
	}
	if json.Unmarshal(data, &payload) != nil || len(payload.ItemList) == 0 {
		return nil
	}
	return payload.ItemList[0]
}

func douyinHeaders(settings config.Settings) map[string]string {
	return map[string]string{
		"User-Agent":      core.MobileUA,
		"Referer":         "https://www.douyin.com/",
		"Accept-Language": "zh-CN,zh;q=0.9",
		"Cookie":          settings.DouyinCookie,
	}
}

func mapOf(value any) map[string]any {
	if node, ok := value.(map[string]any); ok {
		return node
	}
	return map[string]any{}
}

func listOf(value any) []any {
	if list, ok := value.([]any); ok {
		return list
	}
	return nil
}

func buildDouyinResult(item map[string]any, awemeID, sourceURL string, settings config.Settings) (*core.ParseResult, error) {
	video := mapOf(item["video"])
	images := listOf(item["images"])
	if len(images) == 0 {
		images = listOf(item["image_infos"])
	}
	if len(images) == 0 {
		images = listOf(mapOf(item["image_post_info"])["images"])
	}
	author := mapOf(item["author"])
	duration := intVal(video["duration"]) / 1000

	items := []core.MediaItem{}
	kind := "video"
	if len(images) > 0 {
		kind = "images"
		picked := images
		if settings.MaxImages > 0 && len(picked) > settings.MaxImages {
			picked = picked[:settings.MaxImages]
		}
		for index, image := range picked {
			url := firstURL(image)
			if url == "" {
				continue
			}
			items = append(items, core.MediaItem{
				URL: url, Kind: "image", Quality: "原图", Ext: "jpg",
				Note: fmt.Sprintf("第 %d 张", index+1),
			})
		}
	} else {
		playURL := firstURL(video["play_addr"])
		if playURL == "" {
			playURL = firstURL(video["download_addr"])
		}
		if playURL != "" {
			if strings.Contains(playURL, "playwm") {
				playURL = strings.ReplaceAll(playURL, "playwm", "play")
			}
			height := intVal(video["height"])
			quality := "无水印"
			if height > 0 {
				quality = fmt.Sprintf("%dP", height)
			}
			items = append(items, core.MediaItem{
				URL: playURL, Kind: "video", Quality: quality,
				Height: height, Ext: "mp4",
			})
		}
	}
	if len(items) == 0 {
		return nil, core.NewError("作品里没有找到可下载的媒体地址", "可能是直播间、合集或受限作品", "")
	}

	title := strings.TrimSpace(str(item["desc"]))
	if title == "" {
		title = "抖音作品 " + awemeID
	}
	extra := map[string]string{
		"作品号": awemeID,
		"点赞":  str(mapOf(item["statistics"])["digg_count"]),
	}
	return &core.ParseResult{
		Platform: "douyin", PlatformName: "抖音", Kind: kind,
		Title: title, Author: strings.TrimSpace(str(author["nickname"])),
		Avatar: firstURL(author["avatar_thumb"]),
		Cover:  firstNonEmpty(firstURL(video["origin_cover"]), firstURL(video["cover"])),
		Duration: duration, Description: truncate(str(item["desc"]), 500),
		SourceURL: sourceURL, Items: items, Extra: extra,
	}, nil
}
