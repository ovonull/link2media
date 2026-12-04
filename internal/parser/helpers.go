// 解析器共用的小工具。
package parser

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"link2media/internal/core"
)

var (
	ogTitlePattern = regexp.MustCompile(`(?i)<meta[^>]+property=["']og:title["'][^>]+content=["']([^"']+)`)
	twTitlePattern = regexp.MustCompile(`(?i)<meta[^>]+name=["']twitter:title["'][^>]+content=["']([^"']+)`)
	titlePattern   = regexp.MustCompile(`(?i)<title[^>]*>([^<]+)</title>`)
	metaPattern    = regexp.MustCompile(`(?i)<meta[^>]+(property|name)=["'](?:og:)?%s["'][^>]+content=["']([^"']*)`)
)

func fetchBytes(ctx context.Context, client *http.Client, rawURL string, headers map[string]string) ([]byte, int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, "", err
	}
	for key, value := range headers {
		if value != "" {
			req.Header.Set(key, value)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 12<<20))
	return data, resp.StatusCode, resp.Request.URL.String(), err
}

func fetchJSON(ctx context.Context, client *http.Client, rawURL string, headers map[string]string, out any) (int, error) {
	data, status, _, err := fetchBytes(ctx, client, rawURL, headers)
	if err != nil {
		return status, err
	}
	if status >= 400 {
		return status, core.NewError(fmt.Sprintf("源站返回 HTTP %d", status), "稍后重试或检查 Cookie", "blocked")
	}
	if err := json.Unmarshal(data, out); err != nil {
		return status, core.NewError("接口返回的不是合法数据", "可能触发了风控，稍后重试", "parse_failed")
	}
	return status, nil
}

func decodeOne(raw string) (any, error) {
	var value any
	err := json.NewDecoder(strings.NewReader(raw)).Decode(&value)
	return value, err
}

func str(value any) string {
	switch item := value.(type) {
	case string:
		return item
	case json.Number:
		return item.String()
	case float64:
		return strconv.FormatInt(int64(item), 10)
	case int:
		return strconv.Itoa(item)
	case bool:
		return strconv.FormatBool(item)
	default:
		return ""
	}
}

func intVal(value any) int {
	switch item := value.(type) {
	case float64:
		return int(item)
	case json.Number:
		n, _ := strconv.Atoi(item.String())
		return n
	case int:
		return item
	case string:
		n, _ := strconv.Atoi(item)
		return n
	default:
		return 0
	}
}

func firstURL(value any) string {
	node, ok := value.(map[string]any)
	if !ok {
		return ""
	}
	list, ok := node["url_list"].([]any)
	if !ok || len(list) == 0 {
		return ""
	}
	return str(list[0])
}

func pickTitleFromHTML(html string) string {
	for _, pattern := range []*regexp.Regexp{ogTitlePattern, twTitlePattern, titlePattern} {
		if match := pattern.FindStringSubmatch(html); len(match) > 1 {
			return strings.TrimSpace(match[1])
		}
	}
	return ""
}

func metaContent(html, name string) string {
	pattern := regexp.MustCompile(fmt.Sprintf(metaPattern.String(), regexp.QuoteMeta(name)))
	if match := pattern.FindStringSubmatch(html); len(match) > 2 {
		return strings.TrimSpace(match[2])
	}
	return ""
}

func cleanTitle(title string, suffixes ...string) string {
	value := strings.TrimSpace(title)
	for {
		changed := false
		for _, suffix := range suffixes {
			if suffix != "" && strings.HasSuffix(value, suffix) {
				value = strings.TrimSpace(strings.TrimSuffix(value, suffix))
				changed = true
			}
		}
		if !changed || value == "" {
			return value
		}
	}
}

var wallTitles = []string{
	"sina visitor system", "登录", "sign in", "log in",
	"just a moment", "安全验证", "验证码", "access denied",
}

func hitWall(finalURL, title string, wallHosts ...string) bool {
	loweredURL := strings.ToLower(finalURL)
	for _, host := range wallHosts {
		if strings.Contains(loweredURL, host) {
			return true
		}
	}
	loweredTitle := strings.ToLower(title)
	for _, mark := range wallTitles {
		if strings.Contains(loweredTitle, mark) {
			return true
		}
	}
	return false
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
