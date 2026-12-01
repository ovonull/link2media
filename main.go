package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"link2media/internal/config"
	"link2media/internal/server"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--health" {
		healthCheck()
		return
	}
	settings := config.Load()
	parseClient, downloadClient, err := server.NewClients(settings)
	if err != nil {
		log.Fatal(err)
	}
	platforms := []string{}
	for key := range settings.Platforms {
		platforms = append(platforms, key)
	}
	log.Printf("服务启动：平台=%s，代理=%s，单文件上限=%dMB，yt-dlp=%s",
		strings.Join(platforms, ","), firstNonEmpty(settings.Proxy, "直连"), settings.MaxSizeMB, settings.YtDlpBin)
	log.Printf("管理后台：%s", adminState(settings))

	handler := server.NewHandler(settings, parseClient, downloadClient)
	address := fmt.Sprintf("%s:%d", settings.Host, settings.Port)
	log.Printf("监听 %s", address)
	log.Fatal(http.ListenAndServe(address, handler))
}

func healthCheck() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8090"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/api/config")
	if err != nil {
		os.Exit(1)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		os.Exit(1)
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// adminState 说明后台是否可用，省得登录时才去猜。
func adminState(settings config.Settings) string {
	if strings.TrimSpace(settings.AdminPassword) != "" {
		return "已启用，访问 /admin 登录"
	}
	return "未启用，没读到 ADMIN_PASSWORD（放在启动目录或可执行文件旁的 .env，容器里要加环境变量）"
}
