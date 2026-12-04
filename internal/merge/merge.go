// Package merge 管理 yt-dlp + ffmpeg 的音视频合并任务。
// YouTube 的高画质格式都是分轨，服务端下载后合成 mp4 才能在线播放。
package merge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"link2media/internal/config"
	"link2media/internal/util"
)

const (
	StatusPending = "pending"
	StatusRunning = "running"
	StatusDone    = "done"
	StatusFailed  = "failed"

	fileTTL       = 24 * time.Hour
	cleanInterval = 10 * time.Minute
)

type Task struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	Height    int       `json:"height"`
	Quality   string    `json:"quality"`
	Progress  string    `json:"progress,omitempty"`
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	FilePath  string    `json:"-"`
}

type Manager struct {
	mu       sync.RWMutex
	tasks    map[string]*Task
	dataDir  string
	bin      string
	settings config.Settings
}

func NewManager(settings config.Settings) *Manager {
	dir := settings.DataDir
	if dir == "" {
		dir = "data"
	}
	m := &Manager{
		tasks:    map[string]*Task{},
		dataDir:  filepath.Join(dir, "merged"),
		bin:      settings.YtDlpBin,
		settings: settings,
	}
	_ = os.MkdirAll(m.dataDir, 0o700)
	m.cleanup()
	go m.cleanLoop()
	return m
}

// cleanLoop 每 10 分钟清一次过期文件。cleanup 只在启动时跑一次，
// 服务长期不重启的话文件会一直堆着，所以要有定时器。
func (m *Manager) cleanLoop() {
	ticker := time.NewTicker(cleanInterval)
	defer ticker.Stop()
	for range ticker.C {
		m.cleanup()
	}
}

// UpdateSettings lets the admin panel change proxy/cookie without a restart.
func (m *Manager) UpdateSettings(settings config.Settings) {
	wasOn := m.settings.MergeAutoClean
	m.mu.Lock()
	m.settings = settings
	m.mu.Unlock()
	// 从关到开时立即清一次，不用等下一个 10 分钟。
	if settings.MergeAutoClean && !wasOn {
		m.cleanup()
	}
}

func newID() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

// Start enqueues a merge task and returns it. The actual work runs in background.
func (m *Manager) Start(_ context.Context, rawURL string, height int) (*Task, error) {
	if height <= 0 {
		return nil, errors.New("画质无效")
	}
	m.mu.RLock()
	settings := m.settings
	bin := m.bin
	dir := m.dataDir
	m.mu.RUnlock()

	if bin == "" {
		return nil, errors.New("yt-dlp 未配置")
	}
	if _, err := exec.LookPath(bin); err != nil {
		// yt-dlp may be an absolute path that LookPath handles; fall back to stat.
		if _, statErr := os.Stat(bin); statErr != nil {
			return nil, errors.New("yt-dlp 不可用")
		}
	}

	task := &Task{
		ID:        newID(),
		Status:    StatusPending,
		Height:    height,
		Quality:   fmt.Sprintf("%dP", height),
		CreatedAt: time.Now(),
		FilePath:  filepath.Join(dir, newID()+".mp4"),
	}
	m.mu.Lock()
	m.tasks[task.ID] = task
	m.mu.Unlock()

	// HTTP 请求返回后 ctx 会被取消，合并必须在独立上下文里继续跑。
	go m.run(context.Background(), task, rawURL, settings)
	return task, nil
}

func (m *Manager) run(ctx context.Context, task *Task, rawURL string, settings config.Settings) {
	m.setStatus(task, StatusRunning, "")

	// yt-dlp downloads both tracks and ffmpeg merges them. Need a JS runtime
	// in the image (deno) and ffmpeg on PATH; both are in the Dockerfile.
	selector := fmt.Sprintf("bestvideo[height<=%d]+bestaudio/bestvideo+bestaudio/best[height<=%d]", task.Height, task.Height)
	args := []string{
		"-f", selector,
		"--merge-output-format", "mp4",
		"--no-playlist",
		"--socket-timeout", "30",
		"--retries", "2",
		"--newline",
		"-o", task.FilePath,
	}
	if settings.Proxy != "" {
		args = append(args, "--proxy", settings.Proxy)
	}
	if settings.YouTubeCookie != "" {
		cookiePath := filepath.Join(settings.DataDir, "youtube-cookies.txt")
		if _, err := os.Stat(cookiePath); err == nil {
			args = append(args, "--cookies", cookiePath)
		}
	}
	args = append(args, rawURL)

	cmd := exec.CommandContext(ctx, settings.YtDlpBin, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		detail := string(output)
		if len(detail) > 300 {
			detail = detail[len(detail)-300:]
		}
		m.setStatus(task, StatusFailed, "合并失败："+detail)
		return
	}
	if _, err := os.Stat(task.FilePath); err != nil {
		m.setStatus(task, StatusFailed, "合并完成但没有生成文件")
		return
	}
	m.setStatus(task, StatusDone, "")
}

func (m *Manager) setStatus(task *Task, status, errText string) {
	m.mu.Lock()
	task.Status = status
	task.Error = errText
	m.mu.Unlock()
}

func (m *Manager) Get(id string) (*Task, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	task, ok := m.tasks[id]
	if !ok {
		return nil, false
	}
	copy := *task
	return &copy, true
}

// FilePath returns the merged file for a finished task.
func (m *Manager) FilePath(id string) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	task, ok := m.tasks[id]
	if !ok || task.Status != StatusDone {
		return "", false
	}
	return task.FilePath, true
}

// cleanup removes old merged files and their task entries.
func (m *Manager) cleanup() {
	m.mu.RLock()
	enabled := m.settings.MergeAutoClean
	m.mu.RUnlock()
	if !enabled {
		return
	}
	entries, err := os.ReadDir(m.dataDir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-fileTTL)
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.Remove(filepath.Join(m.dataDir, entry.Name()))
	}
	m.mu.Lock()
	for id, task := range m.tasks {
		if task.CreatedAt.Before(cutoff) {
			delete(m.tasks, id)
		}
	}
	m.mu.Unlock()
}

// Sign builds the signed token for the merged file endpoint.
func Sign(secret, id string) (string, int64) {
	return util.SignURL(secret, "merge", id, 3600)
}

// SortedTasks is used by the admin status view.
func (m *Manager) SortedTasks() []Task {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make([]Task, 0, len(m.tasks))
	for _, task := range m.tasks {
		result = append(result, *task)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].CreatedAt.After(result[j].CreatedAt)
	})
	return result
}

// Stats reports merged file usage for the admin panel.
func (m *Manager) AutoCleanEnabled() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.settings.MergeAutoClean
}

func (m *Manager) Stats() (files int, bytes int64) {
	entries, err := os.ReadDir(m.dataDir)
	if err != nil {
		return 0, 0
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || info.IsDir() {
			continue
		}
		files++
		bytes += info.Size()
	}
	return files, bytes
}

// Purge deletes all merged files and their task entries.
// Running tasks are left alone: their output will be written after this call.
func (m *Manager) Purge() (int, error) {
	entries, err := os.ReadDir(m.dataDir)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if err := os.Remove(filepath.Join(m.dataDir, entry.Name())); err == nil {
			removed++
		}
	}
	m.mu.Lock()
	m.tasks = map[string]*Task{}
	m.mu.Unlock()
	return removed, nil
}
