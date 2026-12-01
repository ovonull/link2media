package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"link2media/internal/config"
)

func testHandler(t *testing.T) *Handler {
	t.Helper()
	settings := config.Settings{
		Host: "127.0.0.1", Port: 8090, WebDir: "../../web",
		MaxSizeMB: 200, MaxDurationSec: 900, MaxHeight: 2160, MaxImages: 5,
		SignSecret: "test-secret", SignTTL: 600, DownloadEnabled: true,
		RequestTimeout: 20,
		AdminPassword:  "secret", AdminSecret: "session-secret", DataDir: t.TempDir(),
		Platforms: map[string]bool{
			"bilibili": true, "douyin": true, "xiaohongshu": true, "youtube": true,
			"twitter": true, "weibo": true, "zhihu": true, "github": true,
		},
	}
	parseClient, downloadClient, err := NewClients(settings)
	if err != nil {
		t.Fatal(err)
	}
	return NewHandler(settings, parseClient, downloadClient)
}

func TestConfigEndpoint(t *testing.T) {
	recorder := httptest.NewRecorder()
	testHandler(t).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/config", nil))
	if recorder.Code != 200 || !strings.Contains(recorder.Body.String(), `"max_size_mb":200`) {
		t.Fatalf("配置接口不对：%d %s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Data struct {
			Platforms []map[string]any `json:"platforms"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil || len(payload.Data.Platforms) != 8 {
		t.Fatalf("平台清单不对：%v", err)
	}
}

func TestParseEndpointErrors(t *testing.T) {
	handler := testHandler(t)
	for _, text := range []string{"没有链接", "https://example.com/x"} {
		body := `{"text":"` + text + `"}`
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/api/parse", strings.NewReader(body))
		handler.ServeHTTP(recorder, request)
		var payload map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil || payload["success"] != false {
			t.Fatalf("解析失败响应不对：%s", recorder.Body.String())
		}
		if payload["code"] == "" {
			t.Fatal("失败必须带错误码")
		}
	}
}

func TestDownloadEndpointRejectsBadSignature(t *testing.T) {
	target := "/api/download?platform=bilibili&url=https%3A%2F%2Fcdn.example.com%2Fx.mp4&expires=9999999999&sign=bad"
	recorder := httptest.NewRecorder()
	testHandler(t).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
	if recorder.Code != 403 || !strings.Contains(recorder.Body.String(), "失效") {
		t.Fatalf("签名错误响应不对：%d %s", recorder.Code, recorder.Body.String())
	}
}

func TestIndexAndStatic(t *testing.T) {
	handler := testHandler(t)
	for _, path := range []string{"/", "/static/admin.html"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != 200 || recorder.Body.Len() == 0 {
			t.Fatalf("%s 响应异常：%d", path, recorder.Code)
		}
	}
}

func loginCookie(t *testing.T, handler http.Handler, password string) *http.Cookie {
	t.Helper()
	body := `{"password":"` + password + `"}`
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/admin/login", strings.NewReader(body))
	handler.ServeHTTP(recorder, request)
	cookies := recorder.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatalf("登录没有下发 Cookie：%d %s", recorder.Code, recorder.Body.String())
	}
	return cookies[0]
}

func TestAdminLoginAndAuth(t *testing.T) {
	handler := testHandler(t)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/admin/config", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("未登录必须拒绝：%d", recorder.Code)
	}

	wrong := httptest.NewRecorder()
	body := `{"password":"wrong"}`
	handler.ServeHTTP(wrong, httptest.NewRequest(http.MethodPost, "/api/admin/login", strings.NewReader(body)))
	if wrong.Code != http.StatusUnauthorized {
		t.Fatalf("密码错误必须拒绝：%d", wrong.Code)
	}

	cookie := loginCookie(t, handler, "secret")
	recorder = httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/admin/config", nil)
	request.AddCookie(cookie)
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"has_sign_secret":true`) {
		t.Fatalf("登录后应能读取配置：%d %s", recorder.Code, recorder.Body.String())
	}
}

func TestAdminConfigSaveAppliesAndPersists(t *testing.T) {
	handler := testHandler(t)
	cookie := loginCookie(t, handler, "secret")

	body := `{"values":{"MAX_SIZE_MB":"123","PLATFORMS":"bilibili","SIGN_SECRET":""},"clear":{}}`
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/admin/config", strings.NewReader(body))
	request.AddCookie(cookie)
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "已保存") {
		t.Fatalf("保存失败：%d %s", recorder.Code, recorder.Body.String())
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/config", nil))
	if !strings.Contains(recorder.Body.String(), `"max_size_mb":123`) {
		t.Fatalf("配置没有热生效：%s", recorder.Body.String())
	}

	handler.mu.RLock()
	dataDir := handler.settings.DataDir
	handler.mu.RUnlock()
	stored, err := os.ReadFile(filepath.Join(dataDir, "admin-config.json"))
	if err != nil || !strings.Contains(string(stored), `"MAX_SIZE_MB": "123"`) {
		t.Fatalf("配置没有落盘：%v %s", err, stored)
	}
}

func TestAdminStatus(t *testing.T) {
	handler := testHandler(t)
	cookie := loginCookie(t, handler, "secret")
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/admin/status", nil)
	request.AddCookie(cookie)
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"uptime_sec"`) {
		t.Fatalf("状态接口不对：%d %s", recorder.Code, recorder.Body.String())
	}
}
