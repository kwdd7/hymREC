package danmaku

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAssWriter(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.ass")

	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	AssHeader(f, "1920x1080")

	start := time.Duration(0)
	end := 3500 * time.Millisecond
	for i := 0; i < 5; i++ {
		AssScrollDialogue(f, start+time.Duration(i)*500*time.Millisecond, end+time.Duration(i)*500*time.Millisecond, 40+i*50, "测试弹幕内容")
	}
}

func TestRecorderExportSidecar(t *testing.T) {
	dir := t.TempDir()
	r := NewRecorder(10 * time.Minute)

	base := time.Now().Add(-3 * time.Minute)
	for i := 0; i < 20; i++ {
		at := base.Add(time.Duration(i) * 8 * time.Second)
		r.Add("弹幕文本 #"+string(rune('A'+i%6)), at)
	}
	for i := 20; i < 40; i++ {
		at := base.Add(time.Duration(i) * 8 * time.Second)
		r.Add("完全不同的新话题弹幕 #"+string(rune('A'+i%6)), at)
	}

	startAt := base
	stopAt := base.Add(10 * time.Minute)
	basePath := filepath.Join(dir, "hym_clip_topic_20261127_174825")

	files, err := r.ExportSidecar(basePath, startAt, stopAt)
	if err != nil {
		t.Fatalf("ExportSidecar error: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("expected files, got none")
	}

	// .ass 和 .json 都应该存在
	assPath := basePath + ".ass"
	jsonPath := basePath + ".danmaku.json"

	if _, err := os.Stat(assPath); err != nil {
		t.Errorf("ass file missing: %v", err)
	}
	if _, err := os.Stat(jsonPath); err != nil {
		t.Errorf("json file missing: %v", err)
	}

	// 读 .ass 验证内容
	b, _ := os.ReadFile(assPath)
	content := string(b)
	if len(content) < 200 {
		t.Errorf("ass content too short: %d bytes", len(content))
	}
	if !contains(content, "[Script Info]") {
		t.Error("ass missing [Script Info] header")
	}
	if !contains(content, "Dialogue:") {
		t.Error("ass missing Dialogue lines")
	}
	if !contains(content, "\\move") {
		t.Error("ass missing \\move tag (scrolling animation)")
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
