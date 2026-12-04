// 解析器注册表。
package parser

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"link2media/internal/core"
	"link2media/internal/util"
)

var shortLinkUA = map[string]string{
	"b23.tv":       core.DesktopUA,
	"v.douyin.com": core.MobileUA,
	"xhslink.com":  core.DesktopUA,
	"t.cn":         core.DesktopUA,
}

var registry = []core.Parser{
	NewBilibiliParser(),
	NewDouyinYtDlpParser(),
	NewXiaohongshuParser(),
	NewYoutubeParser(),
	NewTwitterParser(),
	NewWeiboParser(),
	NewZhihuParser(),
	NewGithubParser(),
}

func All() []core.Parser { return registry }

func FindParser(rawURL string) (core.Parser, error) {
	host := util.HostOf(rawURL)
	for _, item := range registry {
		for _, candidate := range item.Hosts() {
			if host == candidate || strings.HasSuffix(host, "."+candidate) {
				return item, nil
			}
		}
	}
	return nil, core.NewError(
		fmt.Sprintf("暂不支持 %s 站点的链接", firstNonEmpty(host, "该")),
		"目前支持 B站、抖音、小红书、YouTube、X/Twitter、微博、知乎、GitHub",
		"unsupported",
	)
}

func IsShortLink(host string) bool {
	_, ok := shortLinkUA[host]
	return ok
}

func ExpandShortLink(ctx context.Context, rawURL string, client *http.Client) string {
	host := util.HostOf(rawURL)
	ua := shortLinkUA[host]
	if ua == "" {
		ua = core.DesktopUA
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return rawURL
	}
	req.Header.Set("User-Agent", ua)
	resp, err := client.Do(req)
	if err != nil {
		return rawURL
	}
	defer resp.Body.Close()
	final := resp.Request.URL.String()
	if strings.HasPrefix(final, "http") {
		return final
	}
	return rawURL
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
