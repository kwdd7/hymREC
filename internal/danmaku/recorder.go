package danmaku

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Recorder 弹幕 sidecar 录制器。
//
// 职责：
//  1. 维护带时间戳的弹幕滑窗（环形缓冲）
//  2. 按时间范围导出 .ass（飘动字幕）+ .json（结构化）
//
// 典型使用场景：在 video 切片 Rotate/OnStop 时，把 [startAt, stopAt]
// 时间段内的弹幕写入同名 sidecar 文件，播放器自动识别加载。
type Recorder struct {
	mu sync.Mutex

	keep time.Duration // 滑窗保留时长
	hits []RecHit       // 带时间戳的弹幕缓存
}

// RecHit 一条带时间戳的弹幕记录。
type RecHit struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// NewRecorder 创建弹幕录制器。
func NewRecorder(keep time.Duration) *Recorder {
	if keep <= 0 {
		keep = 45 * time.Minute // 默认留 45 分钟窗口
	}
	return &Recorder{keep: keep}
}

// Add 向滑窗添加一条弹幕（线程安全）。
func (r *Recorder) Add(text string, at time.Time) {
	if text == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hits = append(r.hits, RecHit{Text: text, At: at})
	r.trimLocked(at)
}

// HitsInRange 返回 [start, end] 时间范围内的弹幕（按时间升序）。
func (r *Recorder) HitsInRange(start, end time.Time) []RecHit {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.trimLocked(end)

	out := make([]RecHit, 0, len(r.hits))
	for _, h := range r.hits {
		if h.At.Before(start) {
			continue
		}
		if h.At.After(end) {
			break // hits 按时间 append，后面的只会更晚
		}
		out = append(out, h)
	}
	return out
}

// Reset 清空滑窗（切换直播会话时调用）。
func (r *Recorder) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hits = r.hits[:0]
}

// Count 当前滑窗内的弹幕数量（调试用）。
func (r *Recorder) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.hits)
}

func (r *Recorder) trimLocked(now time.Time) {
	cutoff := now.Add(-r.keep)
	i := 0
	for i < len(r.hits) && r.hits[i].At.Before(cutoff) {
		i++
	}
	if i > 0 {
		r.hits = r.hits[i:]
	}
}

// ExportSidecar 导出时间范围内的弹幕为同名 .ass + .json sidecar 文件。
// basePath 期望不含扩展名，例如 "recordings/hym_clip_topic_20261127_172100"。
//
// 返回生成的文件列表（可能为空，范围里没弹幕时不会创建文件）。
func (r *Recorder) ExportSidecar(basePath string, startAt, stopAt time.Time) ([]string, error) {
	hits := r.HitsInRange(startAt, stopAt)
	if len(hits) == 0 {
		return nil, nil
	}

	if err := os.MkdirAll(filepath.Dir(basePath), 0o755); err != nil {
		return nil, fmt.Errorf("创建弹幕输出目录: %w", err)
	}

	var files []string

	// 1. .json sidecar（结构化，方便后续前端播放器叠加）
	jsonPath := basePath + ".danmaku.json"
	if err := writeJSON(jsonPath, hits, startAt); err != nil {
		return files, err
	}
	files = append(files, jsonPath)

	// 2. .ass sidecar（飘动字幕，播放器自动加载）
	assPath := basePath + ".ass"
	if err := writeASS(assPath, hits, startAt); err != nil {
		return files, err
	}
	files = append(files, assPath)

	return files, nil
}

func writeJSON(path string, hits []RecHit, base time.Time) error {
	type hit struct {
		Text  string  `json:"text"`
		Start float64 `json:"start"` // 相对切片开头的秒数
	}
	data := make([]hit, len(hits))
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].At.Before(hits[j].At) })
	for i, h := range hits {
		data[i] = hit{Text: h.Text, Start: h.At.Sub(base).Seconds()}
	}
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func writeASS(path string, hits []RecHit, base time.Time) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	AssHeader(f, "")

	// 弹幕 Y 坐标分配：避免重叠
	// 12 个"轨道"轮询，每个轨道高 50px，起始 y=40
	const trackCount = 12
	const trackHeight = 50
	lastEnd := make([]time.Duration, trackCount) // 每个轨道最后一条弹幕的结束时间

	// 按到达时间排序（稳定排序，保证同时到达的弹幕顺序一致）
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].At.Before(hits[j].At) })

	for _, h := range hits {
		offset := h.At.Sub(base)
		if offset < 0 {
			offset = 0
		}
		// 飘动时长：3.5s 基础，长弹幕加成
		dur := 3500 * time.Millisecond
		end := offset + dur

		// 选一个可用轨道（此轨道最后一条已结束或还没开始）
		track := 0
		for t := 0; t < trackCount; t++ {
			if lastEnd[t] <= offset {
				track = t
				break
			}
			if t == trackCount-1 {
				// 所有轨道都忙，选最早结束的
				minIdx := 0
				for i := 1; i < trackCount; i++ {
					if lastEnd[i] < lastEnd[minIdx] {
						minIdx = i
					}
				}
				track = minIdx
			}
		}
		y := 40 + track*trackHeight
		lastEnd[track] = end

		AssScrollDialogue(f, offset, end, y, h.Text)
	}
	return nil
}

// startAtNotUsed 标记 writeJSON 应该接收 base 参数——后续优化。
// 保留这个类型防止编译器报 unused。
type startAtNotUsed struct{}
