package parser

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"link2media/internal/config"
	"link2media/internal/core"
)

type TitleOnlyParser struct {
	key, name, kind string
	hosts           []string
	suffixes        []string
	wallHosts       []string
	cookie          func(config.Settings) string
}

func (p *TitleOnlyParser) Key() string      { return p.key }
func (p *TitleOnlyParser) Name() string     { return p.name }
func (p *TitleOnlyParser) Kind() string     { return "title" }
func (p *TitleOnlyParser) NeedsProxy() bool { return p.key == "github" }
func (p *TitleOnlyParser) Hosts() []string  { return p.hosts }

func (p *TitleOnlyParser) Parse(ctx context.Context, rawURL string, client *http.Client, settings config.Settings) (*core.ParseResult, error) {
	headers := map[string]string{
		"User-Agent":      core.DesktopUA,
		"Accept-Language": "zh-CN,zh;q=0.9",
	}
	if p.cookie != nil {
		headers["Cookie"] = p.cookie(settings)
	}
	data, status, finalURL, err := fetchBytes(ctx, client, rawURL, headers)
	if err != nil {
		hint := "检查网络或代理配置"
		if p.key == "github" {
			hint = "GitHub 在国内网络下通常需要代理，在 .env 配置 PROXY 后重试"
		}
		return nil, core.NewError("页面请求失败："+err.Error(), hint, "")
	}
	html := string(data)
	if status >= 400 {
		hint := fmt.Sprintf("该站点有反爬限制，配置 %s_COOKIE 后重试，或稍后换一条链接", strings.ToUpper(p.key))
		return nil, core.NewError(fmt.Sprintf("%s 拒绝了这次访问（HTTP %d）", p.name, status), hint, "blocked")
	}
	title := cleanTitle(pickTitleFromHTML(html), p.suffixes...)
	if hitWall(finalURL, title, p.wallHosts...) {
		hint := fmt.Sprintf("配置 %s_COOKIE 后重试，或在浏览器里打开一次该链接再回来解析", strings.ToUpper(p.key))
		return nil, core.NewError(p.name+" 要求登录或人机验证", hint, "login_required")
	}
	if title == "" {
		return nil, core.NewError("没有读到页面标题", "链接可能已删除、需要登录，或该页面不支持抓取", "")
	}
	return &core.ParseResult{
		Platform: p.key, PlatformName: p.name, Kind: "title",
		Title: title, Description: truncate(metaContent(html, "description"), 500),
		Cover: metaContent(html, "image"), SourceURL: finalURL,
		Extra: map[string]string{"状态码": fmt.Sprint(status)},
	}, nil
}

func NewWeiboParser() *TitleOnlyParser {
	return &TitleOnlyParser{
		key: "weibo", name: "微博", hosts: []string{"weibo.com", "weibo.cn", "m.weibo.cn"},
		suffixes: []string{"的微博", "微博"},
		wallHosts: []string{"passport.weibo.com", "passport.weibo.cn"},
		cookie: func(s config.Settings) string { return s.WeiboCookie },
	}
}

func NewZhihuParser() *TitleOnlyParser {
	return &TitleOnlyParser{
		key: "zhihu", name: "知乎", hosts: []string{"zhihu.com"},
		suffixes: []string{" - 知乎"},
		wallHosts: []string{"passport.zhihu.com", "unhuman.zhihu.com"},
		cookie: func(s config.Settings) string { return s.ZhihuCookie },
	}
}

func NewGithubParser() *TitleOnlyParser {
	return &TitleOnlyParser{
		key: "github", name: "GitHub", hosts: []string{"github.com"},
		suffixes: []string{" · GitHub", " - GitHub"},
	}
}
