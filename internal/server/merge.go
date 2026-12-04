package server

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"link2media/internal/merge"
	"link2media/internal/util"
)

// startMerge accepts a source URL and target height, then runs yt-dlp+ffmpeg
// in the background. Cookie and proxy come from the live settings.
func (h *Handler) startMerge(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		URL    string `json:"url"`
		Height int    `json:"height"`
	}
	if err := decodeJSON(r, &payload, 8192); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "message": "请求体格式错误"})
		return
	}
	rawURL := strings.TrimSpace(payload.URL)
	if rawURL == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "message": "缺少视频地址"})
		return
	}
	if payload.Height <= 0 || payload.Height > 4320 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "message": "画质无效"})
		return
	}
	if !strings.Contains(rawURL, "youtube.com") && !strings.Contains(rawURL, "youtu.be") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "message": "只有 YouTube 支持合并高清"})
		return
	}

	h.mu.RLock()
	settings := h.settings
	h.mu.RUnlock()
	task, err := h.merger.Start(r.Context(), rawURL, payload.Height)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "message": err.Error()})
		return
	}
	sign, expires := merge.Sign(settings.SignSecret, task.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"data": map[string]any{
			"id": task.ID, "status": task.Status, "quality": task.Quality,
			"expires": expires, "sign": sign,
		},
	})
}

func (h *Handler) mergeStatus(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	task, ok := h.merger.Get(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"success": false, "message": "任务不存在"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": task})
}

// mergeFile streams the finished mp4. Signature covers the task id only.
func (h *Handler) mergeFile(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	id := strings.TrimSpace(query.Get("id"))
	expires, err := strconv.ParseInt(query.Get("expires"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"success": false, "message": "链接已失效"})
		return
	}
	h.mu.RLock()
	secret := h.settings.SignSecret
	h.mu.RUnlock()
	if !util.VerifySignature(secret, "merge", id, expires, query.Get("sign")) {
		writeJSON(w, http.StatusForbidden, map[string]any{"success": false, "message": "链接已失效"})
		return
	}
	path, ok := h.merger.FilePath(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"success": false, "message": "文件尚未准备好"})
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"success": false, "message": "文件不存在"})
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"success": false, "message": "读取文件失败"})
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "merged.mp4", info.ModTime(), f)
}

// decodeJSON 限制请求体大小，避免超大 JSON 打满内存。
func decodeJSON(r *http.Request, dst any, limit int64) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, limit))
	return dec.Decode(dst)
}

// adminMergeStats reports disk usage of merged files.
func (h *Handler) adminMergeStats(w http.ResponseWriter, r *http.Request) {
	files, bytes := h.merger.Stats()
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"data": map[string]any{
			"files": files, "bytes": bytes,
			"size_text":  humanBytes(bytes),
			"auto_clean": h.merger.AutoCleanEnabled(),
		},
	})
}

// adminMergePurge removes all merged files. Requires login.
func (h *Handler) adminMergePurge(w http.ResponseWriter, r *http.Request) {
	removed, err := h.merger.Purge()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"success": false, "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true, "message": "已清理 " + strconv.Itoa(removed) + " 个文件",
	})
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return strconv.FormatInt(n, 10) + " B"
	}
	value := float64(n)
	for _, name := range []string{"KB", "MB", "GB", "TB"} {
		value /= unit
		if value < unit {
			return strconv.FormatFloat(value, 'f', 1, 64) + " " + name
		}
	}
	return strconv.FormatFloat(value/unit, 'f', 1, 64) + " PB"
}
