package parser

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"link2media/internal/config"
	"link2media/internal/core"
)

// 抖音解析走无签名直连：video_id → aweme.snssdk.com/aweme/v1/play/ → 302 CDN。
// www.douyin.com 的业务 API 已上 a_bogus 签名墙，yt-dlp 也过不去；
// 旧版 v1/play 接口只凭 video_id 就能拿直链，不需要 Cookie 或签名。
const (
	douyinPlayAPI = "https://aweme.snssdk.com/aweme/v1/play/"
	douyinShare   = "https://www.iesdouyin.com/share/video/%s/"
	douyinUA      = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15"
)

var (
	douyinNumericPattern = regexp.MustCompile(`/(?:share/)?video/(\d{15,25})`)
	douyinAnyIDPattern   = regexp.MustCompile(`/(\d{15,25})(?:[/?#]|$)`)
	douyinURIPattern     = regexp.MustCompile(`"play_addr":\{"uri":"([^"]+)"`)
	douyinURIFallback    = regexp.MustCompile(`"uri":"(v[0-9a-z]{10,})"`)
	douyinOGTitle        = regexp.MustCompile(`(?i)<meta[^>]+property=["']og:title["'][^>]+content=["']([^"']+)`)
	douyinOGImage        = regexp.MustCompile(`(?i)<meta[^>]+property=["']og:image["'][^>]+content=["']([^"']+)`)
	douyinOGDesc         = regexp.MustCompile(`(?i)<meta[^>]+property=["']og:description["'][^>]+content=["']([^"']+)`)
	douyinAuthor         = regexp.MustCompile(`"nickname":"([^"]{1,80})"`)
	douyinDesc           = regexp.MustCompile(`"desc":"([^"]{1,500})"`)
	douyinCoverList      = regexp.MustCompile(`"(?:origin_cover|cover|thumbnail)":\{(?:"uri":"[^"]*",)?"url_list":\["([^"]+)"`)
	douyinCoverDirect    = regexp.MustCompile(`"(?:origin_cover|cover|thumbnail)":"(https?:[^" ]+)"`)
	douyinTitleTag       = regexp.MustCompile(`(?i)<title>([^<]{1,200})</title>`)
	// 页面里 URL 是 JSON 转义的（https://u002F//u002Fp3-...webp），允许反斜杠和 u002F。
	// 允许 \u002F 里的反斜杠，但用逗号/右花括号挡住 JSON 残余。
	// 只匹配带 -sign 的正文图 CDN。p11.douyinpic.com 的 aweme-avatar 是头像，
	// 既不是图文内容，还会 TLS 握手超时，绝不能抓进图集。
	douyinImageURL = regexp.MustCompile(`https?:[^" <,}]+?[0-9]+-sign\.douyinpic\.com[^" <,}]+?\.(?:webp|jpg|jpeg|png|heic)[^" <,}]*`)
)

type DouyinParser struct{}

func NewDouyinParser() *DouyinParser { return &DouyinParser{} }

func (p *DouyinParser) Key() string      { return "douyin" }
func (p *DouyinParser) Name() string     { return "抖音" }
func (p *DouyinParser) Kind() string     { return "video" }
func (p *DouyinParser) NeedsProxy() bool { return false }
func (p *DouyinParser) Hosts() []string {
	return []string{"douyin.com", "iesdouyin.com", "v.douyin.com"}
}

func douyinHeaders(settings config.Settings) map[string]string {
	return map[string]string{
		"User-Agent": douyinUA,
		"Referer":    "https://www.douyin.com/",
		"Accept":     "*/*",
		"Cookie":     settings.DouyinCookie,
	}
}

func (p *DouyinParser) Parse(ctx context.Context, rawURL string, client *http.Client, settings config.Settings) (*core.ParseResult, error) {
	numericID := ""
	if match := douyinNumericPattern.FindStringSubmatch(rawURL); len(match) > 1 {
		numericID = match[1]
	} else {
		// 短链：跟随 302 从落点提取视频编号。
		_, _, finalURL, err := fetchBytes(ctx, client, rawURL, douyinHeaders(settings))
		if err != nil {
			return nil, core.NewError("抖音短链展开失败", "检查网络后重试", "")
		}
		if strings.Contains(finalURL, "/note/") || strings.Contains(finalURL, "/share/note/") {
			// 图文笔记：从页面 HTML 里抓图片直链。
			return p.parseNote(ctx, client, numericIDFrom(finalURL), rawURL, settings)
		}
		if match := douyinNumericPattern.FindStringSubmatch(finalURL); len(match) > 1 {
			numericID = match[1]
		} else if match := douyinAnyIDPattern.FindStringSubmatch(finalURL); len(match) > 1 {
			numericID = match[1]
		}
	}
	if numericID == "" {
		return nil, core.NewError("没有从链接里识别到视频编号", "请复制抖音 App 分享链接或 www.douyin.com/video/ 开头的地址", "")
	}

	// 尝试多个页面拿 video_id（uri），顺带抓标题/封面/作者。带后台 Cookie。
	videoID := ""
	title, cover, description, author := "", "", "", ""
	pages := []string{
		"https://www.douyin.com/video/" + numericID,
		"https://www.iesdouyin.com/share/video/" + numericID + "/",
	}
	for _, page := range pages {
		data, _, _, err := fetchBytes(ctx, client, page, douyinHeaders(settings))
		if err != nil {
			continue
		}
		html := string(data)
		if title == "" {
			if match := douyinOGTitle.FindStringSubmatch(html); len(match) > 1 {
				title = strings.TrimSpace(match[1])
			}
		}
		if cover == "" {
			if match := douyinOGImage.FindStringSubmatch(html); len(match) > 1 {
				cover = match[1]
			}
		}
		if description == "" {
			if match := douyinOGDesc.FindStringSubmatch(html); len(match) > 1 {
				description = strings.TrimSpace(match[1])
			}
		}
		if author == "" {
			if match := douyinAuthor.FindStringSubmatch(html); len(match) > 1 {
				author = match[1]
			}
		}
		if description == "" {
			if match := douyinDesc.FindStringSubmatch(html); len(match) > 1 {
				description = match[1]
			}
		}
		if cover == "" {
			if match := douyinCoverList.FindStringSubmatch(html); len(match) > 1 {
				cover = decodeDouyinURL(match[1])
			} else if match := douyinCoverDirect.FindStringSubmatch(html); len(match) > 1 {
				cover = decodeDouyinURL(match[1])
			}
		}
		if title == "" {
			if match := douyinTitleTag.FindStringSubmatch(html); len(match) > 1 {
				pageTitle := strings.TrimSpace(match[1])
				if pageTitle != "" && !strings.Contains(pageTitle, "抖音记录美好生活") {
					title = pageTitle
				}
			}
		}
		if match := douyinURIPattern.FindStringSubmatch(html); len(match) > 1 {
			videoID = match[1]
			break
		}
		if match := douyinURIFallback.FindStringSubmatch(html); len(match) > 1 {
			videoID = match[1]
			break
		}
	}
	if title == "" {
		title = description
	}
	if title == "" {
		title = "抖音作品 " + numericID
	}
	if videoID == "" {
		hint := "公开视频也可能需要验证；请稍后重试，或在 App 里保存后上传文件"
		if settings.DouyinCookie == "" {
			hint = "请在后台「站点 Cookie → 抖音」填入浏览器复制的 Cookie 后重试"
		}
		return nil, core.NewError("抖音没有返回视频地址", hint, "douyin_blocked")
	}

	// v1/play 用 302 给 CDN 直链。不跟随重定向才能拿到 Location。
	ratio := "540p"
	if settings.MaxHeight >= 1080 {
		ratio = "1080p"
	} else if settings.MaxHeight >= 720 {
		ratio = "720p"
	}
	playURL := douyinPlayAPI + "?video_id=" + videoID + "&ratio=" + ratio + "&line=0"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, playURL, nil)
	if err != nil {
		return nil, core.NewError("构造播放请求失败", "", "")
	}
	for key, value := range douyinHeaders(settings) {
		req.Header.Set(key, value)
	}
	noRedirect := *client
	noRedirect.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		return nil, core.NewError("抖音播放接口请求失败", "稍后重试", "")
	}
	defer resp.Body.Close()
	cdnURL := strings.TrimSpace(resp.Header.Get("Location"))
	if cdnURL == "" && resp.StatusCode == http.StatusOK {
		// 极少数情况直接 200 返回视频流。
		contentType := strings.ToLower(resp.Header.Get("Content-Type"))
		if strings.Contains(contentType, "video") {
			cdnURL = playURL
		}
	}
	if cdnURL == "" {
		return nil, core.NewError(
			"抖音播放接口没有返回直链",
			"旧接口可能已下线；请稍后重试",
			"douyin_blocked",
		)
	}

	height := map[string]int{"540p": 540, "720p": 720, "1080p": 1080}[ratio]
	return &core.ParseResult{
		Platform: "douyin", PlatformName: "抖音", Kind: "video",
		Title: title, Author: author, Cover: cover,
		Description: description, SourceURL: rawURL,
		Items: []core.MediaItem{{
			URL: cdnURL, Kind: "video", Quality: ratio,
			Height: height, Ext: "mp4", Note: "无水印",
		}},
		Extra: map[string]string{"作品号": numericID},
	}, nil
}

// decodeDouyinURL 还原抖音页面 JSON 里的转义斜杠。
// 页面里 https:// 常被写成 https:/u002F/u002F 或 https:////，直接用浏览器会 404。
func decodeDouyinURL(raw string) string {
	raw = strings.ReplaceAll(raw, `\u002F`, `/`)
	raw = strings.ReplaceAll(raw, `\u002f`, `/`)
	raw = strings.ReplaceAll(raw, `\/`, `/`)
	// 页面 HTML 里 & 常写成 &amp;（有时双重转义）。不还原会让参数名变成
	// amp;x-expires，签名失效。循环处理直到没有实体。
	for strings.Contains(raw, "&amp;") {
		raw = strings.ReplaceAll(raw, "&amp;", "&")
	}
	return strings.TrimSpace(raw)
}

// numericIDFrom 从落点 URL 里取作品编号。
func numericIDFrom(rawURL string) string {
	if match := douyinAnyIDPattern.FindStringSubmatch(rawURL); len(match) > 1 {
		return match[1]
	}
	return ""
}

// parseNote 解析图文笔记。抖音没有开放的图文 API，直接从页面 HTML 里抓图片直链。
// 页面里的 URL 是 JSON 转义的（\u002F），要解码；同一张图会有多种尺寸，去重保留首次。
func (p *DouyinParser) parseNote(ctx context.Context, client *http.Client, noteID, sourceURL string, settings config.Settings) (*core.ParseResult, error) {
	if noteID == "" {
		return nil, core.NewError("没有从链接里识别到作品编号", "请复制抖音 App 里的图文分享链接", "")
	}
	pages := []string{
		"https://www.douyin.com/note/" + noteID,
		"https://www.iesdouyin.com/share/note/" + noteID + "/",
	}
	title, description, author, cover := "", "", "", ""
	seen := map[string]int{}
	images := []core.MediaItem{}
	for _, page := range pages {
		data, _, _, err := fetchBytes(ctx, client, page, douyinHeaders(settings))
		if err != nil {
			continue
		}
		html := string(data)
		if title == "" {
			if match := douyinOGTitle.FindStringSubmatch(html); len(match) > 1 {
				title = strings.TrimSpace(match[1])
			}
		}
		if description == "" {
			if match := douyinDesc.FindStringSubmatch(html); len(match) > 1 {
				description = strings.TrimSpace(match[1])
			}
		}
		if author == "" {
			if match := douyinAuthor.FindStringSubmatch(html); len(match) > 1 {
				author = match[1]
			}
		}
		for _, match := range douyinImageURL.FindAllString(html, -1) {
			url := decodeDouyinURL(match)
			if strings.Contains(url, "aweme-avatar") || strings.Contains(url, "/aweme/") {
				continue
			}
			// 尾部可能残留 JSON 的转义引号，截到第一个反斜杠或引号。
			if i := strings.IndexAny(url, `\"`); i > 0 {
				url = url[:i]
			}
			// 同一张图在多节点(p3/p9)、多尺寸(~tplv)重复出现，按对象 ID 去重。
			// 页面里同一对象会有多份签名 URL，保留 x-expires 最大（最新）的那份。
			key := douyinImageKey(url)
			if key == "" {
				continue
			}
			if index, ok := seen[key]; ok {
				if imageExpires(url) > imageExpires(images[index].URL) {
					images[index].URL = url
				}
				continue
			}
			seen[key] = len(images)
			images = append(images, core.MediaItem{
				URL: url, Kind: "image", Ext: "webp",
				Quality: "原图", Note: "第 " + strconv.Itoa(len(images)+1) + " 张",
			})
			if len(images) >= 20 {
				break
			}
		}
		if len(images) > 0 {
			cover = images[0].URL
			break
		}
	}
	if len(images) == 0 {
		return nil, core.NewError(
			"抖音图文没有返回图片",
			"页面可能需要登录或触发风控；请稍后重试，或在 App 里保存图片后上传",
			"douyin_note",
		)
	}
	if settings.MaxImages > 0 && len(images) > settings.MaxImages {
		images = images[:settings.MaxImages]
	}
	if title == "" {
		title = description
	}
	if title == "" {
		title = "抖音图文 " + noteID
	}
	return &core.ParseResult{
		Platform: "douyin", PlatformName: "抖音", Kind: "images",
		Title: title, Author: author, Cover: cover,
		Description: description, SourceURL: sourceURL,
		Items: images,
		Extra: map[string]string{"作品号": noteID},
	}, nil
}

// douyinImageKey 取图片对象 ID 作去重键，跟 CDN 节点和尺寸无关。
// https://p9-sign.douyinpic.com/tos-cn-i-0813c001/ABC~tplv-xxx.webp?sig → ABC
func douyinImageKey(rawURL string) string {
	// 去掉查询串。
	if i := strings.Index(rawURL, "?"); i > 0 {
		rawURL = rawURL[:i]
	}
	// 取路径最后一段。
	if i := strings.LastIndex(rawURL, "/"); i >= 0 {
		rawURL = rawURL[i+1:]
	}
	// 去掉尺寸后缀。
	if i := strings.Index(rawURL, "~tplv"); i > 0 {
		rawURL = rawURL[:i]
	}
	// 去掉扩展名。
	if i := strings.LastIndex(rawURL, "."); i > 0 {
		rawURL = rawURL[:i]
	}
	return rawURL
}

// imageExpires 取图片 URL 里的 x-expires 时间戳，没有则返回 0。
func imageExpires(rawURL string) int64 {
	if i := strings.Index(rawURL, "x-expires="); i >= 0 {
		rest := rawURL[i+len("x-expires="):]
		if j := strings.IndexAny(rest, "&"); j > 0 {
			rest = rest[:j]
		}
		if value, err := strconv.ParseInt(rest, 10, 64); err == nil {
			return value
		}
	}
	return 0
}
