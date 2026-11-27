package pipeline

import (
	"sort"
	"strings"
	"sync"
	"time"
)

// TopicDetector L1 话题签名漂移检测器。
//
// 原理：维护最近 window_seconds 内的弹幕 + ASR 文本，从中提取高频词 top-K 排序，
// 作为当前话题的"签名"。每秒对比签名变化率（Jaccard 相似度），超过阈值即判定
// 话题漂移，触发上层 Rotate 强制分段。
//
// 优点：零 API 成本、实时性好（秒级响应）、基于 hymREC 已有数据。
// 缺点：效果取决于弹幕/ASR 质量；主播沉默时签名稳定（话题没变化本来就不该切）。
type TopicDetector struct {
	mu sync.Mutex

	window  time.Duration
	topK    int
	thresh  float64

	// 语料缓存：窗口内所有原始文本片段 + 时间戳
	hits []hit

	// 上一次采样的话题签名（高频词集合），用于漂移对比
	prevWords map[string]struct{}

	// 连续稳定计数：避免签名抖动造成误切。
	// 连续 N 秒都判定漂移才真正触发一次，触发后清零。
	driftCount    int
	needCooldown  bool
	lastTriggerAt time.Time
}

type hit struct {
	text string
	at   time.Time
}

// 默认 stop words：高频但无语义贡献的助词/语气词/弹幕通用词。
// 简化版：覆盖常见中文助词即可，不用追求完整列表。
var topicStopWords = map[string]struct{}{
	"的": {}, "了": {}, "吗": {}, "是": {}, "在": {}, "啊": {},
	"吧": {}, "呢": {}, "哦": {}, "嗯": {}, "呀": {}, "哈": {},
	"我": {}, "你": {}, "他": {}, "她": {}, "它": {}, "我们": {},
	"你们": {}, "他们": {}, "这个": {}, "那个": {}, "这些": {},
	"那些": {}, "什么": {}, "怎么": {}, "这样": {}, "那样": {},
	"好": {}, "好的": {}, "谢谢": {}, "哈哈": {}, "哈哈哈": {},
	"666": {}, "牛逼": {}, "nb": {}, "牛": {}, "棒": {},
	"？": {}, "?": {}, "！": {}, "!": {}, "。": {}, "，": {},
	"、": {}, "~": {}, "～": {}, "…": {}, "...": {}, ".": {},
}

// NewTopicDetector 创建话题检测器。
func NewTopicDetector(windowSeconds, topK int, shiftThreshold float64) *TopicDetector {
	if windowSeconds <= 0 {
		windowSeconds = 120
	}
	if topK <= 0 {
		topK = 15
	}
	if shiftThreshold <= 0 || shiftThreshold > 1 {
		shiftThreshold = 0.5
	}
	return &TopicDetector{
		window: time.Duration(windowSeconds) * time.Second,
		topK:   topK,
		thresh: shiftThreshold,
	}
}

// AddText 向检测器输入一段文本（弹幕或 ASR 识别结果）。
// 上层调用，多线程安全。
func (t *TopicDetector) AddText(text string, at time.Time) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.hits = append(t.hits, hit{text: text, at: at})
	t.trimLocked(at)
}

// CheckShift 每秒采样一次：计算当前话题签名，和上一秒比 Jaccard 相似度。
// 返回 true 表示话题已漂移（应触发 Rotate）。
//
// 做了防抖：连续 2 秒判定漂移才触发一次，触发后进入 5 秒冷却。
func (t *TopicDetector) CheckShift(now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	// 冷却期
	if t.needCooldown && now.Sub(t.lastTriggerAt) < 5*time.Second {
		return false
	}
	// 刚触发过，但冷却期已过
	if t.needCooldown && now.Sub(t.lastTriggerAt) >= 5*time.Second {
		t.needCooldown = false
		t.driftCount = 0
	}

	t.trimLocked(now)
	current := t.currentWordsLocked()

	if t.prevWords == nil {
		t.prevWords = current
		return false
	}

	sim := jaccard(t.prevWords, current)
	// 更新 prev 为当前采样（下一秒再对比）
	t.prevWords = current

	if sim > t.thresh {
		// 相似度高 = 没漂移 → 重置计数
		t.driftCount = 0
		return false
	}

	// 相似度低 = 可能漂移
	t.driftCount++
	if t.driftCount >= 2 {
		t.driftCount = 0
		t.needCooldown = true
		t.lastTriggerAt = now
		return true
	}
	return false
}

// CurrentWords 返回当前话题签名（调试/监控面板用）。
func (t *TopicDetector) CurrentWords() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	words := make([]string, 0, len(t.currentWordsLocked()))
	for w := range t.currentWordsLocked() {
		words = append(words, w)
	}
	sort.Strings(words)
	return words
}

// Reset 重置检测器（切换直播会话时调用）。
func (t *TopicDetector) Reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.hits = nil
	t.prevWords = nil
	t.driftCount = 0
	t.needCooldown = false
}

// currentWordsLocked 从 hits 中提取 top-K 高频词集合。
// 调用方须持锁。
func (t *TopicDetector) currentWordsLocked() map[string]struct{} {
	counts := make(map[string]int)
	for _, h := range t.hits {
		for _, w := range splitWords(h.text) {
			if _, skip := topicStopWords[w]; skip {
				continue
			}
			if len(w) < 2 {
				continue
			}
			counts[w]++
		}
	}
	if len(counts) == 0 {
		return map[string]struct{}{}
	}
	type kv struct {
		w string
		c int
	}
	list := make([]kv, 0, len(counts))
	for w, c := range counts {
		list = append(list, kv{w, c})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].c != list[j].c {
			return list[i].c > list[j].c
		}
		return list[i].w < list[j].w
	})
	k := t.topK
	if len(list) < k {
		k = len(list)
	}
	out := make(map[string]struct{}, k)
	for i := 0; i < k; i++ {
		out[list[i].w] = struct{}{}
	}
	return out
}

// trimLocked 清理窗口外的旧数据。
func (t *TopicDetector) trimLocked(now time.Time) {
	if t.window <= 0 {
		return
	}
	cutoff := now.Add(-t.window)
	kept := t.hits[:0]
	for _, h := range t.hits {
		if h.at.After(cutoff) {
			kept = append(kept, h)
		}
	}
	t.hits = kept
}

// splitWords 简单分词：按非中文字符 + 空格切分，保留 2 字以上片段。
// hymREC 场景不需要精确中文分词，粗粒度即可。
func splitWords(text string) []string {
	fields := strings.FieldsFunc(text, func(r rune) bool {
		if r >= 0x4e00 && r <= 0x9fff {
			return false // 中文保留
		}
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return false // 英文/数字保留
		}
		return true
	})
	return fields
}

// jaccard 两个集合的 Jaccard 相似度 = |A ∩ B| / |A ∪ B|。
// 都为空时返回 1（完全相同，不漂移）。
func jaccard(a, b map[string]struct{}) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 1.0
	}
	if len(a) == 0 || len(b) == 0 {
		return 0.0
	}
	inter := 0
	for k := range a {
		if _, ok := b[k]; ok {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 1.0
	}
	return float64(inter) / float64(union)
}
