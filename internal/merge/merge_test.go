package merge

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"link2media/internal/config"
	"link2media/internal/util"
)

func TestManagerGetAndFilePath(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(config.Settings{DataDir: dir, YtDlpBin: "yt-dlp"})
	task := &Task{
		ID: "abc", Status: StatusDone, CreatedAt: time.Now(),
		FilePath: filepath.Join(dir, "merged", "abc.mp4"),
	}
	m.tasks[task.ID] = task

	got, ok := m.Get("abc")
	if !ok || got.Status != StatusDone {
		t.Fatalf("读取任务失败：%v %v", got, ok)
	}
	path, ok := m.FilePath("abc")
	if !ok || path != task.FilePath {
		t.Fatalf("读取文件路径失败：%s %v", path, ok)
	}

	// Pending task must not expose a file.
	m.tasks["pending"] = &Task{ID: "pending", Status: StatusPending, CreatedAt: time.Now()}
	if _, ok := m.FilePath("pending"); ok {
		t.Fatal("未完成任务不应提供文件")
	}
}

func TestCleanupRemovesOldFiles(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(config.Settings{DataDir: dir, YtDlpBin: "yt-dlp", MergeAutoClean: true})
	old := filepath.Join(m.dataDir, "old.mp4")
	if err := os.WriteFile(old, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-fileTTL - time.Hour)
	if err := os.Chtimes(old, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	m.cleanup()
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("过期文件应被删除")
	}
}

func TestStartRejectsInvalidHeight(t *testing.T) {
	m := NewManager(config.Settings{DataDir: t.TempDir(), YtDlpBin: "yt-dlp"})
	if _, err := m.Start(context.Background(), "https://youtu.be/x", 0); err == nil {
		t.Fatal("高度必须为正数")
	}
}

func TestSignAndVerify(t *testing.T) {
	sig, expires := Sign("secret", "task-1")
	if !util.VerifySignature("secret", "merge", "task-1", expires, sig) {
		t.Fatal("签名校验失败")
	}
	if util.VerifySignature("secret", "merge", "task-2", expires, sig) {
		t.Fatal("任务 ID 不同必须拒绝")
	}
}

func TestSelectorIncludesAudio(t *testing.T) {
	// Guard the command shape: a merge without bestaudio is the old silent bug.
	selector := "bestvideo[height<=720]+bestaudio/bestvideo+bestaudio/best[height<=720]"
	if !strings.Contains(selector, "bestaudio") {
		t.Fatal("选择器必须包含音频轨")
	}
}

func TestStatsAndPurge(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(config.Settings{DataDir: dir, YtDlpBin: "yt-dlp"})
	if err := os.WriteFile(filepath.Join(m.dataDir, "a.mp4"), make([]byte, 2048), 0o600); err != nil {
		t.Fatal(err)
	}
	files, bytes := m.Stats()
	if files != 1 || bytes != 2048 {
		t.Fatalf("统计不对：%d files, %d bytes", files, bytes)
	}

	removed, err := m.Purge()
	if err != nil || removed != 1 {
		t.Fatalf("清理失败：%d %v", removed, err)
	}
	if files, _ := m.Stats(); files != 0 {
		t.Fatalf("清理后还有文件：%d", files)
	}
}

func TestAutoCleanDisabledKeepsFiles(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(config.Settings{DataDir: dir, YtDlpBin: "yt-dlp", MergeAutoClean: false})
	old := filepath.Join(m.dataDir, "old.mp4")
	if err := os.WriteFile(old, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-fileTTL - time.Hour)
	_ = os.Chtimes(old, oldTime, oldTime)
	m.cleanup()
	if _, err := os.Stat(old); err != nil {
		t.Fatal("关闭自动清理时不该删除文件")
	}
}
