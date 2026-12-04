package parser

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"link2media/internal/config"
	"link2media/internal/core"
)

func TestFindParser(t *testing.T) {
	cases := map[string]string{
		"https://www.bilibili.com/video/BV1xx411c7mD":                  "bilibili",
		"https://www.douyin.com/video/7069543727328398622":             "douyin",
		"https://www.xiaohongshu.com/explore/6a3c7aa6000000001003e071": "xiaohongshu",
		"https://youtu.be/abcdefghijk":                                 "youtube",
		"https://x.com/someone/status/1":                               "twitter",
		"https://weibo.com/1/abc":                                      "weibo",
		"https://www.zhihu.com/question/1":                             "zhihu",
		"https://github.com/yt-dlp/yt-dlp":                             "github",
	}
	for rawURL, expected := range cases {
		item, err := FindParser(rawURL)
		if err != nil || item.Key() != expected {
			t.Fatalf("%s 识别失败：%v", rawURL, err)
		}
	}
	_, err := FindParser("https://www.example.com/video/1")
	if err == nil {
		t.Fatal("未知站点必须被拒绝")
	} else if platformError, ok := err.(*core.PlatformError); !ok || platformError.Code != "unsupported" {
		t.Fatalf("错误码不对：%v", err)
	}
}

func TestQnCandidatesDoNotSkipLevels(t *testing.T) {
	candidates := qnCandidates(2160)
	joined := "," + strings.Join(intsToStrings(candidates), ",") + ","
	if !strings.Contains(joined, ",126,") || !strings.Contains(joined, ",120,") || !strings.Contains(joined, ",80,") {
		t.Fatalf("画质档位缺失：%s", joined)
	}
	if strings.Index(joined, ",120,") > strings.Index(joined, ",80,") {
		t.Fatal("120 必须在 80 之前尝试")
	}
	if strings.Contains(joined, ",127,") || qnCandidates(0)[0] != 127 {
		t.Fatal("不限清晰度时应包含最高档")
	}
}

func TestYtDlpWithoutFFmpegRejectsSeparateTracks(t *testing.T) {
	settings := config.Settings{MaxSizeMB: 200, MaxHeight: 1080}
	formats := []map[string]any{
		{"url": "https://cdn/v.mp4", "height": 1080, "vcodec": "h264", "acodec": "none"},
		{"url": "https://cdn/a.m4a", "height": 0, "vcodec": "none", "acodec": "aac"},
	}
	items, warning := pickYTItems(formats, settings, false, "youtube")
	if len(items) != 0 || warning == "" {
		t.Fatalf("分轨应被拒绝：%d %s", len(items), warning)
	}
	merged := []map[string]any{{"url": "https://cdn/v.mp4", "height": 1080, "vcodec": "h264", "acodec": "aac"}}
	items, warning = pickYTItems(merged, settings, false, "youtube")
	if len(items) != 1 || warning != "" {
		t.Fatalf("合并格式应可用：%d %s", len(items), warning)
	}
}

func intsToStrings(values []int) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		result = append(result, strconv.Itoa(value))
	}
	return result
}

func TestTranslateYtErrorBotDetection(t *testing.T) {
	err := translateYtError(errors.New("exit status 1"), "Sign in to confirm you're not a bot. Use --cookies", false)
	platformError, ok := err.(*core.PlatformError)
	if !ok || platformError.Code != "youtube_cookies" {
		t.Fatalf("反爬错误没被识别：%v", err)
	}
	if !strings.Contains(platformError.Hint, "cookies.txt") {
		t.Fatalf("提示里没有 cookies 文件说明：%s", platformError.Hint)
	}
}

func TestTranslateYtErrorPrivateStillWorks(t *testing.T) {
	err := translateYtError(errors.New("exit status 1"), "ERROR: This video is private", false)
	platformError, ok := err.(*core.PlatformError)
	if !ok || !strings.Contains(platformError.Message, "私密") {
		t.Fatalf("私密视频判断被破坏：%v", err)
	}
}

func TestWriteNetscapeCookies(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cookies.txt")
	if err := writeNetscapeCookies(path, " VISITOR_INFO1_LIVE = abc123 ; YSC=xyz; ; broken ", ".youtube.com"); err != nil {
		t.Fatalf("写 cookies 失败：%v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 cookies 失败：%v", err)
	}
	text := string(data)
	if !strings.HasPrefix(text, "# Netscape HTTP Cookie File\n") {
		t.Fatalf("缺少 Netscape 头：%s", text)
	}
	if !strings.Contains(text, ".youtube.com\tTRUE\t/\tTRUE\t") || !strings.Contains(text, "\tVISITOR_INFO1_LIVE\tabc123\n") {
		t.Fatalf("cookie 行格式不对：%s", text)
	}
	if !strings.Contains(text, "\tYSC\txyz\n") {
		t.Fatalf("第二个 cookie 丢失：%s", text)
	}
	if strings.Contains(text, "\tTRUE\t0\t") {
		t.Fatalf("过期时间不能是 0，否则 http.cookiejar 会丢弃 cookie：%s", text)
	}
	if strings.Contains(text, "broken") {
		t.Fatalf("无 value 的项应被跳过：%s", text)
	}
}

func TestYoutubeCookiePathPrefersString(t *testing.T) {
	dir := t.TempDir()
	settings := config.Settings{DataDir: dir, YouTubeCookie: "A=1"}
	path := cookiePathFor("youtube", settings)
	if path != filepath.Join(dir, "youtube-cookies.txt") {
		t.Fatalf("路径不对：%s", path)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("文件未生成：%v", err)
	}

	settings.YouTubeCookie = ""
	settings.YouTubeCookiesFile = filepath.Join(dir, "manual.txt")
	if err := os.WriteFile(settings.YouTubeCookiesFile, []byte("# Netscape HTTP Cookie File\n"), 0o600); err != nil {
		t.Fatalf("写手动文件失败：%v", err)
	}
	if got := cookiePathFor("youtube", settings); got != settings.YouTubeCookiesFile {
		t.Fatalf("应回退到手动文件路径：%s", got)
	}
}

func TestPickYTItemsSetsVideoKind(t *testing.T) {
	formats := []map[string]any{
		{"url": "https://cdn/video.mp4", "height": 720, "vcodec": "avc1", "acodec": "mp4a", "ext": "mp4"},
	}
	settings := config.Settings{MaxHeight: 1080, MaxSizeMB: 0}
	items, warning := pickYTItems(formats, settings, true, "youtube")
	if warning != "" || len(items) == 0 {
		t.Fatalf("没取到格式：%s", warning)
	}
	for _, item := range items {
		if item.Kind != "video" {
			t.Fatalf("yt-dlp 结果必须标为 video，否则前端过滤掉：%q", item.Kind)
		}
	}
}

func TestMergeHeightsCollectsTracks(t *testing.T) {
	formats := []map[string]any{
		{"height": 2160, "vcodec": "vp9", "acodec": "none", "ext": "webm"},
		{"height": 1080, "vcodec": "avc1", "acodec": "none", "ext": "mp4"},
		{"height": 720, "vcodec": "avc1", "acodec": "mp4a", "ext": "mp4"},
		{"height": 360, "vcodec": "avc1", "acodec": "mp4a", "ext": "mp4"},
		{"height": 240, "vcodec": "avc1", "acodec": "none", "ext": "mp4"},
		{"height": 480, "vcodec": "avc1", "acodec": "none", "ext": "mhtml"},
	}
	got := mergeHeights(formats)
	if len(got) != 3 || got[0] != 2160 || got[1] != 1080 || got[2] != 720 {
		t.Fatalf("档位应降序且只含 >=480 的直连视频轨：%v", got)
	}
}

func TestDouyinUsesNativeParser(t *testing.T) {
	item, err := FindParser("https://www.douyin.com/video/7372550000000000000")
	if err != nil || item.Key() != "douyin" {
		t.Fatalf("抖音解析未注册：%v", err)
	}
	if _, ok := item.(*DouyinParser); !ok {
		t.Fatalf("抖音应使用原生直连解析器，实际 %T", item)
	}
	if item.NeedsProxy() {
		t.Fatal("抖音不需要代理")
	}
}

func TestDouyinPatterns(t *testing.T) {
	url := "https://v.douyin.com/abc123/"
	if !douyinNumericPattern.MatchString("https://www.douyin.com/video/7372550000000000000") {
		t.Fatal("视频页编号正则失效")
	}
	html := `xxx"play_addr":{"uri":"v0300fg100abcdefg123"}yyy`
	match := douyinURIPattern.FindStringSubmatch(html)
	if len(match) < 2 || match[1] != "v0300fg100abcdefg123" {
		t.Fatalf("play_addr uri 提取失败：%v", match)
	}
	html2 := `xxx"uri":"v1234567890abcdef"yyy`
	match2 := douyinURIFallback.FindStringSubmatch(html2)
	if len(match2) < 2 || match2[1] != "v1234567890abcdef" {
		t.Fatalf("兜底 uri 提取失败：%v", match2)
	}
	_ = url
}

func TestPickYTItemsDouyinAllowsZeroHeight(t *testing.T) {
	formats := []map[string]any{
		{"url": "https://cdn/dy.mp4", "height": 0, "vcodec": "h264", "acodec": "aac", "ext": "mp4"},
	}
	items, warning := pickYTItems(formats, config.Settings{}, true, "douyin")
	if warning != "" || len(items) != 1 {
		t.Fatalf("抖音无高度格式应保留：%d %s", len(items), warning)
	}
}

func TestDouyinCookieUsesDouyinDomain(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dy.txt")
	if err := writeNetscapeCookies(path, "msToken=abc; ttwid=xyz", ".douyin.com"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	text := string(data)
	if !strings.Contains(text, ".douyin.com\tTRUE\t/\tTRUE\t") || !strings.Contains(text, "\tmsToken\tabc\n") {
		t.Fatalf("抖音 Cookie 域名不对：%s", text)
	}
	if strings.Contains(text, ".youtube.com") {
		t.Fatalf("不应混入 YouTube 域名：%s", text)
	}
}

func TestDouyinMetaExtraction(t *testing.T) {
	html := `<meta property="og:title" content="测试视频标题">
	<meta property="og:image" content="https://p.example.com/cover.jpg">
	<meta property="og:description" content="视频简介">
	"author":{"nickname":"测试作者"}`
	title := douyinOGTitle.FindStringSubmatch(html)
	cover := douyinOGImage.FindStringSubmatch(html)
	desc := douyinOGDesc.FindStringSubmatch(html)
	author := douyinAuthor.FindStringSubmatch(html)
	if len(title) < 2 || title[1] != "测试视频标题" {
		t.Fatalf("标题提取失败：%v", title)
	}
	if len(cover) < 2 || cover[1] != "https://p.example.com/cover.jpg" {
		t.Fatalf("封面提取失败：%v", cover)
	}
	if len(desc) < 2 || desc[1] != "视频简介" {
		t.Fatalf("描述提取失败：%v", desc)
	}
	if len(author) < 2 || author[1] != "测试作者" {
		t.Fatalf("作者提取失败：%v", author)
	}
}

func TestDecodeDouyinURL(t *testing.T) {
	bs := "\\"
	raw := "https:" + bs + "u002F" + bs + "u002F" + "p11-sign.douyinpic.com" + bs + "u002F" + "cover.webp?sc=cover"
	want := "https://p11-sign.douyinpic.com/cover.webp?sc=cover"
	if got := decodeDouyinURL(raw); got != want {
		t.Fatalf("解码失败：\n got: %s\nwant: %s", got, want)
	}
	raw2 := "https:" + bs + "/" + bs + "/" + "example.com" + bs + "/" + "a.jpg"
	if got := decodeDouyinURL(raw2); got != "https://example.com/a.jpg" {
		t.Fatalf("反斜杠转义解码失败：%s", got)
	}
}

func TestDouyinAnyIDPattern(t *testing.T) {
	// 图文笔记落点是 /note/<id>，能抓到编号。
	match := douyinAnyIDPattern.FindStringSubmatch("https://www.douyin.com/note/7372550000000000000")
	if len(match) < 2 || match[1] != "7372550000000000000" {
		t.Fatalf("note ID 提取失败：%v", match)
	}
	match2 := douyinAnyIDPattern.FindStringSubmatch("https://www.douyin.com/video/7372550000000000000")
	if len(match2) < 2 || match2[1] != "7372550000000000000" {
		t.Fatalf("video ID 提取失败：%v", match2)
	}
}

func TestDouyinImageURLPattern(t *testing.T) {
	bs := "\\"
	// 页面里的转义形式：https:/u002F/u002Fp3-sign.douyinpic.com/u002Fxxx.webp
	html := `"images":[{"url_list":["https:` + bs + `u002F` + bs + `u002Fp3-sign.douyinpic.com` + bs + `u002Ftos-cn-i-0813` + bs + `u002Fimg1.webp?x-expires=123"]}]`
	matches := douyinImageURL.FindAllString(html, -1)
	if len(matches) == 0 {
		t.Fatalf("图片 URL 正则没匹配到：%s", html)
	}
	got := decodeDouyinURL(matches[0])
	if !strings.HasPrefix(got, "https://p3-sign.douyinpic.com/") || !strings.HasSuffix(got, ".webp?x-expires=123") {
		t.Fatalf("解码后的图片 URL 不对：%s", got)
	}
}

func TestDouyinImageURLNoJSONLeak(t *testing.T) {
	bs := "\\"
	// URL 后面紧跟 JSON 的引号和逗号，正则不能把它们吞进去。
	html := `"url_list":["https:` + bs + `u002F` + bs + `u002Fp3-sign.douyinpic.com` + bs + `u002Fa.webp?x-expires=1&x-signature=ABC` + bs + `"],"uri":"v123"`
	matches := douyinImageURL.FindAllString(html, -1)
	if len(matches) != 1 {
		t.Fatalf("应只匹配 1 个 URL，实际 %d：%v", len(matches), matches)
	}
	url := decodeDouyinURL(matches[0])
	if i := strings.IndexAny(url, `\"`); i > 0 {
		url = url[:i]
	}
	if url != "https://p3-sign.douyinpic.com/a.webp?x-expires=1&x-signature=ABC" {
		t.Fatalf("URL 被污染：%s", url)
	}
}

func TestDouyinImageKey(t *testing.T) {
	u1 := "https://p3-sign.douyinpic.com/tos-cn-i-0813c001/ABC123~tplv-a:540:q75.webp?x-expires=1"
	u2 := "https://p9-sign.douyinpic.com/tos-cn-i-0813c001/ABC123~tplv-b:1080:q75.webp?x-signature=xyz"
	u3 := "https://p9-sign.douyinpic.com/tos-cn-i-0813c001/DIFF456~tplv-a:540:q75.webp"
	if douyinImageKey(u1) != "ABC123" {
		t.Fatalf("key1 不对：%s", douyinImageKey(u1))
	}
	if douyinImageKey(u1) != douyinImageKey(u2) {
		t.Fatal("同图不同节点/尺寸应去重")
	}
	if douyinImageKey(u1) == douyinImageKey(u3) {
		t.Fatal("不同图不该合并")
	}
}

func TestDouyinImageExcludesAvatar(t *testing.T) {
	bs := "\\"
	avatar := `https:` + bs + `u002F` + bs + `u002Fp11.douyinpic.com` + bs + `u002Faweme` + bs + `u002F100x100` + bs + `u002Faweme-avatar` + bs + `Ua.jpeg?from=1`
	content := `https:` + bs + `u002F` + bs + `u002Fp9-sign.douyinpic.com` + bs + `u002Ftos-cn-i-0813c001` + bs + `Ua.webp?x-expires=1`
	html := `"data":["` + avatar + `","` + content + `"]`
	matches := douyinImageURL.FindAllString(html, -1)
	if len(matches) != 1 {
		t.Fatalf("应只匹配正文图，实际 %d 条：%v", len(matches), matches)
	}
	if !strings.Contains(matches[0], "-sign.douyinpic.com") {
		t.Fatalf("匹配到的不是签名 CDN：%s", matches[0])
	}
}

func TestDecodeDouyinURLAmp(t *testing.T) {
	raw := "https://p9-sign.douyinpic.com/a.webp?x-expires=1&amp;x-signature=ABC&amp;from=2"
	want := "https://p9-sign.douyinpic.com/a.webp?x-expires=1&x-signature=ABC&from=2"
	if got := decodeDouyinURL(raw); got != want {
		t.Fatalf("&amp; 未还原：\n got: %s\nwant: %s", got, want)
	}
}
