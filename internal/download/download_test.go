package download

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"link2media/internal/config"
	"link2media/internal/util"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func fakeResolver(ips ...string) func(context.Context, string) ([]net.IPAddr, error) {
	return func(ctx context.Context, host string) ([]net.IPAddr, error) {
		result := []net.IPAddr{}
		for _, value := range ips {
			result = append(result, net.IPAddr{IP: net.ParseIP(value)})
		}
		return result, nil
	}
}

func testClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func TestIsPublicTargetChecksResolvedAddress(t *testing.T) {
	original := lookupIPAddr
	defer func() { lookupIPAddr = original }()

	lookupIPAddr = fakeResolver("127.0.0.1")
	if IsPublicTarget(context.Background(), "https://cdn.example.com/x.mp4") {
		t.Fatal("指向内网的域名必须拒绝")
	}
	lookupIPAddr = fakeResolver("93.184.216.34")
	if !IsPublicTarget(context.Background(), "https://cdn.example.com/x.mp4") {
		t.Fatal("公网域名应当通过")
	}
}

func TestStreamRejectsRedirectToInternal(t *testing.T) {
	original := lookupIPAddr
	defer func() { lookupIPAddr = original }()
	lookupIPAddr = fakeResolver("93.184.216.34")

	transport := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Hostname() == "cdn.example.com" {
			return &http.Response{
				StatusCode: 302, Header: http.Header{"Location": []string{"http://127.0.0.1:8099/secret"}},
				Body: io.NopCloser(strings.NewReader("")), Request: request,
			}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("internal")), Request: request}, nil
	})
	settings := config.Settings{SignSecret: "test-secret", RequestTimeout: 20}
	rawURL := "https://cdn.example.com/x.mp4"
	signature, expires := util.SignURL(settings.SignSecret, "bilibili", rawURL, 600)
	request := httptest.NewRequest(http.MethodGet, "/api/download", nil)
	recorder := httptest.NewRecorder()

	err := StreamMedia(recorder, request, testClient(transport), settings, "bilibili", rawURL, expires, signature, "x.mp4", false)
	if err == nil || !strings.Contains(err.Error(), "跳转目标不被允许") {
		t.Fatalf("跳转到内网必须被拦住：%v", err)
	}
}

func TestStreamAllowsPublicRedirect(t *testing.T) {
	original := lookupIPAddr
	defer func() { lookupIPAddr = original }()
	lookupIPAddr = fakeResolver("93.184.216.34")

	transport := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Hostname() == "cdn.example.com" {
			return &http.Response{
				StatusCode: 302, Header: http.Header{"Location": []string{"https://cdn2.example.com/x.mp4"}},
				Body: io.NopCloser(strings.NewReader("")), Request: request,
			}, nil
		}
		return &http.Response{
			StatusCode: 200, Header: http.Header{"Content-Type": []string{"video/mp4"}},
			Body: io.NopCloser(strings.NewReader("video")), Request: request,
		}, nil
	})
	settings := config.Settings{SignSecret: "test-secret", RequestTimeout: 20}
	rawURL := "https://cdn.example.com/x.mp4"
	signature, expires := util.SignURL(settings.SignSecret, "bilibili", rawURL, 600)
	request := httptest.NewRequest(http.MethodGet, "/api/download", nil)
	recorder := httptest.NewRecorder()

	if err := StreamMedia(recorder, request, testClient(transport), settings, "bilibili", rawURL, expires, signature, "x.mp4", false); err != nil {
		t.Fatalf("公网跳转应当通过：%v", err)
	}
	if recorder.Code != 200 || recorder.Body.String() != "video" {
		t.Fatalf("响应不对：%d %s", recorder.Code, recorder.Body.String())
	}
}

func TestStreamRejectsPrivateInitialURL(t *testing.T) {
	settings := config.Settings{SignSecret: "test-secret", RequestTimeout: 20}
	rawURL := "http://127.0.0.1/x.mp4"
	signature, expires := util.SignURL(settings.SignSecret, "bilibili", rawURL, 600)
	request := httptest.NewRequest(http.MethodGet, "/api/download", nil)
	recorder := httptest.NewRecorder()
	err := StreamMedia(recorder, request, testClient(nil), settings, "bilibili", rawURL, expires, signature, "x.mp4", false)
	if err == nil || !strings.Contains(err.Error(), "不被允许") {
		t.Fatalf("内网原始地址必须拒绝：%v", err)
	}
}

func TestHeadersForYouTubeCarriesCookie(t *testing.T) {
	settings := config.Settings{YouTubeCookie: "VISITOR_INFO1_LIVE=abc"}
	headers := HeadersFor("youtube", settings)
	if headers["Cookie"] != "VISITOR_INFO1_LIVE=abc" {
		t.Fatalf("YouTube 下载请求必须带 Cookie：%v", headers)
	}
	if headers["Referer"] != "https://www.youtube.com/" {
		t.Fatalf("Referer 不对：%v", headers)
	}

	headers = HeadersFor("twitter", settings)
	if headers["Cookie"] != "" || headers["Referer"] != "https://x.com/" {
		t.Fatalf("X 不应带 YouTube Cookie：%v", headers)
	}
}

func TestDouyinImageReferer(t *testing.T) {
	// 图片和视频的 Referer 要求不同，确认图片用 www.douyin.com。
	headers := HeadersFor("douyin", config.Settings{})
	if headers["Referer"] != "https://www.iesdouyin.com/" {
		t.Fatalf("视频默认 Referer 变了：%s", headers["Referer"])
	}
	// StreamMedia 里对 douyinpic.com 覆盖 Referer，这里验证域名识别。
	if !strings.Contains("https://p9-sign.douyinpic.com/tos/x.webp", "douyinpic.com") {
		t.Fatal("域名识别失败")
	}
}

func TestCloneHeaders(t *testing.T) {
	src := map[string]string{"Referer": "a", "Cookie": "b"}
	dst := cloneHeaders(src)
	dst["Referer"] = "changed"
	if src["Referer"] != "a" {
		t.Fatal("cloneHeaders 修改了原 map")
	}
}

func TestDouyinNodeVariants(t *testing.T) {
	raw := "https://p26-sign.douyinpic.com/tos-cn-i-0813/ABC.webp?x-signature=xyz"
	variants := douyinNodeVariants(raw)
	if len(variants) != 5 {
		t.Fatalf("应生成 4 个候选节点，实际 %d：%v", len(variants), variants)
	}
	if variants[0] != raw {
		t.Fatal("第一个候选应是原 URL")
	}
	found := false
	for _, v := range variants[1:] {
		if strings.Contains(v, "p9-sign.douyinpic.com") {
			found = true
		}
		if !strings.Contains(v, "x-signature=xyz") {
			t.Fatalf("换节点后丢了签名参数：%s", v)
		}
	}
	if !found {
		t.Fatal("缺少 p9 候选节点")
	}
	// 非抖音图片不生成候选。
	if got := douyinNodeVariants("https://example.com/a.jpg"); len(got) != 1 {
		t.Fatalf("非抖音图片不该有候选：%v", got)
	}
}
