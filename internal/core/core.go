// 解析器的公共数据结构。
package core

import (
	"context"
	"net/http"

	"link2media/internal/config"
)

const (
	DesktopUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	MobileUA  = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1"
)

type MediaItem struct {
	URL     string
	Kind    string
	Quality string
	Height  int
	Ext     string
	Size    int64
	Note    string
}

type ParseResult struct {
	Platform     string
	PlatformName string
	Kind         string
	Title        string
	Author       string
	Avatar       string
	Cover        string
	Duration     int
	Description  string
	SourceURL    string
	Items        []MediaItem
	Extra        map[string]string
	Warning      string
	MergeHeights []int // 可服务端合并的视频轨档位（YouTube 分轨）
}

type PlatformError struct {
	Message string
	Hint    string
	Code    string
}

func (e *PlatformError) Error() string { return e.Message }

func NewError(message, hint, code string) *PlatformError {
	if code == "" {
		code = "parse_failed"
	}
	return &PlatformError{Message: message, Hint: hint, Code: code}
}

type Parser interface {
	Key() string
	Name() string
	Kind() string
	NeedsProxy() bool
	Hosts() []string
	Parse(ctx context.Context, rawURL string, client *http.Client, settings config.Settings) (*ParseResult, error)
}
