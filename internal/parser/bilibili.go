package parser

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"

	"link2media/internal/config"
	"link2media/internal/core"
)

const (
	biliViewAPI = "https://api.bilibili.com/x/web-interface/view"
	biliPlayAPI = "https://api.bilibili.com/x/player/playurl"
)

var (
	bvPattern  = regexp.MustCompile(`(?i)(BV[0-9A-Za-z]{10})`)
	avPattern  = regexp.MustCompile(`(?i)/video/av(\d+)`)
	pagePattern = regexp.MustCompile(`[?&]p=(\d+)`)
)

type qualityLevel struct {
	qn     int
	height int
	label  string
}

var qualityTable = []qualityLevel{
	{127, 4320, "8K 超清"}, {126, 2160, "杜比视界"}, {125, 2160, "HDR 真彩"},
	{120, 2160, "4K 超清"}, {116, 1080, "1080P60"}, {112, 1080, "1080P+"},
	{80, 1080, "1080P"}, {74, 720, "720P60"}, {64, 720, "720P"},
	{32, 480, "480P"}, {16, 360, "360P"}, {6, 240, "240P"},
}

type BilibiliParser struct{}

func NewBilibiliParser() *BilibiliParser { return &BilibiliParser{} }

func (p *BilibiliParser) Key() string       { return "bilibili" }
func (p *BilibiliParser) Name() string      { return "哔哩哔哩" }
func (p *BilibiliParser) Kind() string      { return "video" }
func (p *BilibiliParser) NeedsProxy() bool  { return false }
func (p *BilibiliParser) Hosts() []string   { return []string{"bilibili.com", "bilibili.tv"} }

func (p *BilibiliParser) Parse(ctx context.Context, rawURL string, client *http.Client, settings config.Settings) (*core.ParseResult, error) {
	bvid, aid, page := extractBiliIDs(rawURL)
	if bvid == "" && aid == "" {
		return nil, core.NewError("没有从链接里识别到视频编号，请确认是视频详情页链接", "支持 /video/BV 开头、av 号以及 b23.tv 短链", "")
	}
	params := "bvid=" + bvid
	if bvid == "" {
		params = "aid=" + aid
	}
	var view struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			BVID     string `json:"bvid"`
			Title    string `json:"title"`
			Pic      string `json:"pic"`
			Duration int    `json:"duration"`
			Desc     string `json:"desc"`
			CID      int    `json:"cid"`
			Owner    struct {
				Name string `json:"name"`
				Face string `json:"face"`
			} `json:"owner"`
			Pages []struct {
				CID  int    `json:"cid"`
				Part string `json:"part"`
			} `json:"pages"`
		} `json:"data"`
	}
	if _, err := fetchJSON(ctx, client, biliViewAPI+"?"+params, biliHeaders(settings), &view); err != nil {
		return nil, err
	}
	if view.Code != 0 {
		return nil, core.NewError("B 站返回错误："+firstNonEmpty(view.Message, "未知原因"), "视频可能已删除、仅限登录可见或地区受限", "")
	}
	cid := pickCID(view.Data.Pages, view.Data.CID, page)
	if cid == 0 {
		return nil, core.NewError("这个视频没有可播放的分集信息", "", "")
	}

	items, warning, err := p.pickMedia(ctx, client, firstNonEmpty(view.Data.BVID, bvid), cid, settings)
	if err != nil {
		return nil, err
	}
	extra := map[string]string{"bvid": view.Data.BVID, "cid": strconv.Itoa(cid)}
	if len(view.Data.Pages) > 1 {
		index := page - 1
		if index < 0 || index >= len(view.Data.Pages) {
			index = 0
		}
		extra["分P"] = view.Data.Pages[index].Part
	}
	description := truncate(view.Data.Desc, 500)
	return &core.ParseResult{
		Platform: "bilibili", PlatformName: "哔哩哔哩", Kind: "video",
		Title: view.Data.Title, Author: view.Data.Owner.Name, Avatar: view.Data.Owner.Face,
		Cover: view.Data.Pic, Duration: view.Data.Duration, Description: description,
		SourceURL: rawURL, Items: items, Extra: extra, Warning: warning,
	}, nil
}

func (p *BilibiliParser) pickMedia(ctx context.Context, client *http.Client, bvid string, cid int, settings config.Settings) ([]core.MediaItem, string, error) {
	lastMessage := ""
	for _, qn := range qnCandidates(settings.MaxHeight) {
		params := fmt.Sprintf("bvid=%s&cid=%d&platform=html5&high_quality=1&qn=%d&fourk=1", bvid, cid, qn)
		var payload struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Data    struct {
				Quality int `json:"quality"`
				DURL    []struct {
					URL  string `json:"url"`
					Size int64  `json:"size"`
				} `json:"durl"`
			} `json:"data"`
		}
		if _, err := fetchJSON(ctx, client, biliPlayAPI+"?"+params, biliHeaders(settings), &payload); err != nil {
			return nil, "", err
		}
		if payload.Code != 0 {
			lastMessage = payload.Message
			continue
		}
		if len(payload.Data.DURL) == 0 {
			continue
		}
		quality := payload.Data.Quality
		if quality == 0 {
			quality = qn
		}
		height, label := qualityInfo(quality)
		items := []core.MediaItem{}
		for index, part := range payload.Data.DURL {
			if part.URL == "" {
				continue
			}
			item := core.MediaItem{
				URL: part.URL, Kind: "video", Quality: label, Height: height,
				Ext: "mp4", Size: part.Size,
			}
			if len(payload.Data.DURL) > 1 {
				item.Note = fmt.Sprintf("第 %d 段", index+1)
			}
			items = append(items, item)
		}
		warning := ""
		if quality <= 32 {
			warning = "游客态只能拿到较低画质，配置 BILIBILI_COOKIE 后可解锁更高清晰度"
		}
		return items, warning, nil
	}
	message := "没有取到可播放地址"
	if lastMessage != "" {
		message += "（" + lastMessage + "）"
	}
	return nil, "", core.NewError(message, "该视频可能需要大会员或已限制外部分享", "")
}

func biliHeaders(settings config.Settings) map[string]string {
	return map[string]string{
		"User-Agent": core.DesktopUA,
		"Referer":    "https://www.bilibili.com/",
		"Origin":     "https://www.bilibili.com",
		"Cookie":     settings.BilibiliCookie,
	}
}

func extractBiliIDs(rawURL string) (string, string, int) {
	bvid := ""
	if match := bvPattern.FindStringSubmatch(rawURL); len(match) > 1 {
		bvid = match[1]
	}
	aid := ""
	if match := avPattern.FindStringSubmatch(rawURL); len(match) > 1 {
		aid = match[1]
	}
	page := 1
	if match := pagePattern.FindStringSubmatch(rawURL); len(match) > 1 {
		page, _ = strconv.Atoi(match[1])
	}
	if page < 1 {
		page = 1
	}
	return bvid, aid, page
}

func pickCID(pages []struct {
	CID  int    `json:"cid"`
	Part string `json:"part"`
}, fallback int, page int) int {
	if len(pages) > 0 {
		index := page - 1
		if index < 0 || index >= len(pages) {
			index = 0
		}
		return pages[index].CID
	}
	return fallback
}

func qualityInfo(qn int) (int, string) {
	for _, level := range qualityTable {
		if level.qn == qn {
			return level.height, level.label
		}
	}
	return 0, strconv.Itoa(qn)
}

func qnCandidates(maxHeight int) []int {
	ordered := append([]qualityLevel(nil), qualityTable...)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].height > ordered[j].height
	})
	result := []int{}
	for _, level := range ordered {
		if maxHeight == 0 || level.height <= maxHeight {
			result = append(result, level.qn)
		}
	}
	if len(result) == 0 {
		return []int{16}
	}
	return result
}

func truncate(value string, limit int) string {
	runes := []rune(value)
	if len(runes) > limit {
		return string(runes[:limit])
	}
	return value
}
