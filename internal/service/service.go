// 解析编排：提链、展开短链、限额裁剪、签发下载链接。
package service

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"link2media/internal/config"
	"link2media/internal/core"
	"link2media/internal/parser"
	"link2media/internal/util"
)

func ParseInput(ctx context.Context, text string, client *http.Client, settings config.Settings) (map[string]any, error) {
	rawURL := util.ExtractURL(text)
	if rawURL == "" {
		return nil, core.NewError("没有识别到链接", "粘贴视频页地址，或直接粘贴 App 里复制的整段分享文案", "invalid_url")
	}
	host := util.HostOf(rawURL)
	if parser.IsShortLink(host) {
		rawURL = parser.ExpandShortLink(ctx, rawURL, client)
	}
	itemParser, err := parser.FindParser(rawURL)
	if err != nil {
		return nil, err
	}
	if !settings.Platforms[itemParser.Key()] {
		return nil, core.NewError(itemParser.Name()+" 暂未开启", "在 .env 的 PLATFORMS 里加入该平台后重启服务", "platform_disabled")
	}
	result, err := itemParser.Parse(ctx, rawURL, client, settings)
	if err != nil {
		return nil, err
	}
	return Shape(result, settings), nil
}

func Shape(result *core.ParseResult, settings config.Settings) map[string]any {
	warnings := []string{}
	if result.Warning != "" {
		warnings = append(warnings, result.Warning)
	}
	duration := result.Duration
	overDuration := settings.MaxDurationSec > 0 && duration > settings.MaxDurationSec
	if overDuration {
		warnings = append(warnings, "时长 "+util.FormatDuration(duration)+" 超过上限 "+
			util.FormatDuration(settings.MaxDurationSec)+"，未提供下载地址")
	}

	items := []map[string]any{}
	if !overDuration {
		items = filterItems(result.Items, settings, &warnings, result.Platform)
	}
	kind := result.Kind
	if len(items) == 0 && kind != "title" {
		kind = "title"
	}
	return map[string]any{
		"platform": result.Platform, "platform_name": result.PlatformName,
		"kind": kind, "title": result.Title, "author": result.Author,
		"avatar": result.Avatar, "cover": result.Cover,
		"duration": durationOrNil(duration), "duration_text": util.FormatDuration(duration),
		"description": result.Description, "source_url": result.SourceURL,
		"extra": result.Extra, "warning": strings.Join(nonEmpty(warnings), "；"), "items": items,
		"merge_heights": result.MergeHeights,
		"merge_enabled": settings.YtDlpBin != "" && len(result.MergeHeights) > 0,
	}
}

func durationOrNil(value int) any {
	if value <= 0 {
		return nil
	}
	return value
}

func nonEmpty(values []string) []string {
	result := []string{}
	for _, value := range values {
		if value != "" {
			result = append(result, value)
		}
	}
	return result
}

func filterItems(items []core.MediaItem, settings config.Settings, warnings *[]string, platform string) []map[string]any {
	maxBytes := int64(0)
	if settings.MaxSizeMB > 0 {
		maxBytes = int64(settings.MaxSizeMB) * 1024 * 1024
	}
	result := []map[string]any{}
	imageCount := 0
	dropped := 0
	for _, item := range items {
		if item.Kind == "image" {
			imageCount++
			if settings.MaxImages > 0 && imageCount > settings.MaxImages {
				continue
			}
		}
		if maxBytes > 0 && item.Size > maxBytes {
			dropped++
			continue
		}
		quality := item.Quality
		if quality == "" {
			quality = util.QualityLabel(item.Height, "")
		}
		result = append(result, map[string]any{
			"url": item.URL, "download_url": downloadLink(item, settings, platform),
			"kind": item.Kind, "quality": quality, "height": item.Height,
			"ext": item.Ext, "size": item.Size, "size_text": util.FormatSize(item.Size),
			"note": item.Note,
		})
	}
	if dropped > 0 {
		*warnings = append(*warnings, "有 "+strconv.Itoa(dropped)+" 个地址超过 "+strconv.Itoa(settings.MaxSizeMB)+"MB 上限，已过滤")
	}
	if len(result) == 0 && len(items) > 0 {
		*warnings = append(*warnings, "没有符合上限的可用地址")
	}
	return result
}

func downloadLink(item core.MediaItem, settings config.Settings, platform string) string {
	if !settings.DownloadEnabled {
		return ""
	}
	signature, expires := util.SignURL(settings.SignSecret, platform, item.URL, settings.SignTTL)
	query := url.Values{}
	query.Set("platform", platform)
	query.Set("url", item.URL)
	query.Set("expires", strconv.FormatInt(expires, 10))
	query.Set("sign", signature)
	return "/api/download?" + query.Encode()
}
