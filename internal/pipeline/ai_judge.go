package pipeline

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Maicarons/hymREC/internal/ai"
)

// JudgeRequest 一次 AI 高光判定请求。
// 三个回调函数对应三种结果：通过 → 自动触发；灰区 → 入队等人工确认；拒绝 → 放弃。
type JudgeRequest struct {
	At             time.Time
	Source         string   // "asr" | "danmaku"
	Text           string   // 当前 ASR 增量文本（或弹幕触发时的占位文本）
	ContextBefore  string   // 前 30 秒 ASR 上下文
	TriggerKeyword string   // 命中的关键词
	TriggerLevel   string   // "T1" / "T2" / "T3" / "danmaku"
	DanmakuRecent  []string // 最近弹幕列表

	// AutoTrigger 自动放行：score >= AutoApproveScore 时调用。
	AutoTrigger func()
	// Enqueue 入队等人工确认：MinScore <= score < AutoApproveScore 时调用。
	Enqueue func(id string, reason string)
	// Reject 直接拒绝：score < MinScore 或 AI 返回无法解析时调用。
	Reject func(reason string)
}

// askAI 异步发起 AI 高光判定。
// 设计：不阻塞主触发链路（ASR 回调里直接调可能丢帧），用 goroutine 包一下。
// 如果 AI 未启用（noopHighlighter），Judge 会立即返回 Accepted=true，
// 此时 AutoTrigger 被同步调用。
func (p *Pipeline) askAI(ctx context.Context, req JudgeRequest) {
	jinput := ai.JudgeInput{
		Text:           req.Text,
		TriggerKeyword: req.TriggerKeyword,
		TriggerLevel:   req.TriggerLevel,
		ContextBefore:  req.ContextBefore,
		DanmakuRecent:  req.DanmakuRecent,
		TriggerSource:  req.Source,
	}

	// 同步先试：AI 调用很快（deepseek-chat 通常 <1s），如果是 noopHighlighter 立即返回
	result, err := p.ai.Judge(ctx, jinput)
	if err == nil {
		p.applyAIResult(req, result)
		return
	}

	// 同步失败时降级为直接触发，别漏切片
	p.logger.Warn("AI 审核失败，降级为直接触发", "err", err)
	if req.AutoTrigger != nil {
		req.AutoTrigger()
	}
}

// applyAIResult 根据 AI 返回分数 + 配置阈值，决定触发 / 入队 / 拒绝。
//
// 阈值读取 cfg.AI；这是启动时确定的稳定配置，不需要 settingsMu。
func (p *Pipeline) applyAIResult(req JudgeRequest, result ai.JudgeResult) {
	if req.AutoTrigger == nil {
		return
	}
	cfg := p.cfg.AI

	switch {
	case result.Accepted: // deepseekClient.Judge 已按 AutoApproveScore 设置 Accepted
		req.AutoTrigger()
		p.emit(Event{
			Type:    EventAITrigger,
			At:      req.At,
			Source:  req.Source,
			Message: fmt.Sprintf("score=%.2f, reason=%s", result.Score, result.Reason),
		})

	case result.Score < cfg.MinScore:
		if req.Reject != nil {
			req.Reject(fmt.Sprintf("score=%.2f < min_score=%.2f, reason=%s", result.Score, cfg.MinScore, result.Reason))
		}
		p.emit(Event{
			Type:    EventAIRefused,
			At:      req.At,
			Source:  req.Source,
			Message: fmt.Sprintf("score=%.2f, reason=%s", result.Score, result.Reason),
		})

	default: // MinScore <= score < AutoApproveScore：灰区入队
		id := p.aiQueue.Push(aiPendingItem{
			ID:         fmt.Sprintf("%d", time.Now().UnixNano()),
			At:         req.At,
			Source:     req.Source,
			Text:       req.Text,
			Keyword:    req.TriggerKeyword,
			Score:      result.Score,
			Reason:     result.Reason,
			AutoTrigger: req.AutoTrigger,
			Reject:      req.Reject,
		})
		if req.Enqueue != nil {
			req.Enqueue(id, result.Reason)
		}
		p.emit(Event{
			Type:    EventAIDeferred,
			At:      req.At,
			Source:  req.Source,
			Message: fmt.Sprintf("score=%.2f 入队 #%s, reason=%s", result.Score, id, result.Reason),
		})
	}
}

// recentASR 取最近 ASR 累计文本（用于给 AI 上下文）。
// 直接读取 pipeline 上的 lastASRText 快照 + 音频环形缓冲的累计转录。
// 实现上简化为拼接 detector 内部 buffer（max 40 字符不够用），
// 更完整的实现需要维护一个"最近 N 分钟 ASR 累计"的列表。
// 这里先返回当前 lastASRText + ringbuf 前缀（占位，实际使用中可以迭代增强）。
func (p *Pipeline) recentASR() string {
	p.statusMu.RLock()
	defer p.statusMu.RUnlock()
	// 简化实现：只返回最后一次 ASR 文本；如果要完整上下文，需要更复杂的 ringbuffer 配合
	return p.lastASRText
}

// collectRecentDanmaku 收集最近一波弹幕供 AI 参考。
// 当前实现只拿到命中过的弹幕文本列表（从 densityCounter 的 hits 时间戳没法反查原始文本）。
// 完整实现需要 danmaku.Client 额外维护一个"最近 N 条弹幕"的 ringbuffer——这是未来增强点。
// 这里用占位列表表示：AI 仍能看到"最近有弹幕"这个事实。
func (p *Pipeline) collectRecentDanmaku() []string {
	// TODO: 接入 danmaku.Client 的弹幕文本缓冲（当前 Client 只传关键词命中，不缓存全文）
	// 占位实现：返回空列表，AI 会看到"暂无弹幕"并据此判定
	return nil
}

// ---- 队列定义 ----

// aiPendingItem 队列里的一条待审核项。
// 入队后保存 AutoTrigger/Reject 闭包——用户在监控面板点"确认"时调用 AutoTrigger()，
// 点"跳过"时调用 Reject()。item 从队列弹出后这两个闭包即丢弃。
type aiPendingItem struct {
	ID       string
	At       time.Time
	Source   string
	Text     string
	Keyword  string
	Score    float64
	Reason   string

	AutoTrigger func()
	Reject      func(reason string)
}

// aiQueue 有界队列，缓存待人工确认的 AI 审核项。
// 队列满时新项被丢弃（不阻塞），避免用户忘了确认导致队列无限增长。
type aiQueue struct {
	mu    sync.Mutex
	items []aiPendingItem
	max   int
}

func newAIQueue(max int) *aiQueue {
	if max <= 0 {
		max = 32
	}
	return &aiQueue{max: max}
}

// Push 入队；返回队列 ID。队列满时丢弃最老的一条。
func (q *aiQueue) Push(item aiPendingItem) string {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) >= q.max {
		q.items = q.items[1:] // 丢最老
	}
	q.items = append(q.items, item)
	return item.ID
}

// List 返回队列快照（只读，供监控面板 API）。
func (q *aiQueue) List() []aiPendingItem {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]aiPendingItem, len(q.items))
	copy(out, q.items)
	return out
}

// Approve 按 ID 确认一条：弹出队列，调用 AutoTrigger。
// 找不到返回 false。
func (q *aiQueue) Approve(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, it := range q.items {
		if it.ID == id {
			callback := it.AutoTrigger
			q.items = append(q.items[:i], q.items[i+1:]...)
			if callback != nil {
				callback()
			}
			return true
		}
	}
	return false
}

// Reject 按 ID 跳过一条：弹出队列，调用 Reject 闭包（会调用 Reject 或丢弃）。
func (q *aiQueue) Reject(id string, reason string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, it := range q.items {
		if it.ID == id {
			callback := it.Reject
			q.items = append(q.items[:i], q.items[i+1:]...)
			if callback != nil {
				callback(reason)
			}
			return true
		}
	}
	return false
}

// ApproveAll 确认队列所有项。
func (q *aiQueue) ApproveAll() {
	q.mu.Lock()
	items := q.items
	q.items = nil
	q.mu.Unlock()
	for _, it := range items {
		if it.AutoTrigger != nil {
			it.AutoTrigger()
		}
	}
}

// RejectAll 丢弃队列所有项。
func (q *aiQueue) RejectAll(reason string) {
	q.mu.Lock()
	items := q.items
	q.items = nil
	q.mu.Unlock()
	for _, it := range items {
		if it.Reject != nil {
			it.Reject(reason)
		}
	}
}

// QueueSnapshot 队列只读快照（不含闭包，供序列化）。
type QueueSnapshot struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	Source  string    `json:"source"`
	Text    string    `json:"text"`
	Keyword string    `json:"keyword"`
	Score   float64   `json:"score"`
	Reason  string    `json:"reason"`
}

// Snapshot 返回可 JSON 序列化的队列快照。
func (q *aiQueue) Snapshot() []QueueSnapshot {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]QueueSnapshot, len(q.items))
	for i, it := range q.items {
		out[i] = QueueSnapshot{
			ID:      it.ID,
			At:      it.At,
			Source:  it.Source,
			Text:    it.Text,
			Keyword: it.Keyword,
			Score:   it.Score,
			Reason:  it.Reason,
		}
	}
	return out
}

// ---- Pipeline 对 Runner 接口的 AI 队列方法实现 ----

// AIQueueSnapshot 返回当前待人工确认的 AI 审核队列快照（只读，供监控面板 API）。
func (p *Pipeline) AIQueueSnapshot() []QueueSnapshot {
	if p.aiQueue == nil {
		return nil
	}
	return p.aiQueue.Snapshot()
}

// ApproveAIQueue 按 ID 确认一条待审核项：弹出队列并执行 AutoTrigger 回调。
func (p *Pipeline) ApproveAIQueue(id string) bool {
	if p.aiQueue == nil {
		return false
	}
	return p.aiQueue.Approve(id)
}

// RejectAIQueue 按 ID 跳过一条待审核项。
func (p *Pipeline) RejectAIQueue(id, reason string) bool {
	if p.aiQueue == nil {
		return false
	}
	return p.aiQueue.Reject(id, reason)
}
