// Package ai 提供高光语义检测能力：对关键词/弹幕触发的片段做二次审核，
// 用 DeepSeek API 判断是否真的值得切片，替代"命中就切"的粗粒度策略。
//
// 接口抽象见 Highlighter；DeepSeek REST 实现为 deepseekClient。
// 设计约定：
//   - 不阻塞主触发链路：Judge 返回 error 时调用方应降级为"直接触发"，别漏切片；
//   - 一次请求一个上下文：用户可能同时开多个会话，每个会话独立调 AI；
//   - timeout 由调用方传入 ctx 控制，不内置硬编码超时（默认 5s）。
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// JudgeInput 给 AI 的判定输入。
type JudgeInput struct {
	Text           string   // 当前 ASR 增量文本
	TriggerKeyword string   // 命中的关键词（T1/T2/T3）
	TriggerLevel   string   // "T1" / "T2" / "T3" / "danmaku"
	ContextBefore  string   // 前 30~60 秒 ASR 缓存，给 AI 理解上下文
	DanmakuRecent  []string // 最近 10~20 条弹幕文本，辅助判断热度
	TriggerSource  string   // "asr" | "danmaku"
	LiveTitle      string   // 直播间标题（可选，帮助 AI 理解主题）
}

// JudgeResult AI 返回的判定结果。
//
// 判定逻辑建议（可在线调参）：
//   - Score >= AutoApproveScore  → Accepted=true，自动放行
//   - MinScore <= Score < AutoApproveScore → Accepted=false，入队等人工确认
//   - Score < MinScore           → Accepted=false，直接丢弃
type JudgeResult struct {
	Accepted     bool    `json:"accepted"`
	Score        float64 `json:"score"`           // 0~1，语义高光置信度
	Reason       string  `json:"reason"`          // AI 判定理由，展示给人工审核
	SuggestedEnd int     `json:"suggested_end"`   // AI 建议片段时长（秒），0 表示无建议
	RawModel     string  `json:"-"`
}

// Highlighter 高光判定接口。
// 供 pipeline 注入，AI 关闭时用 noop 实现直接放行。
type Highlighter interface {
	Judge(ctx context.Context, input JudgeInput) (JudgeResult, error)
	Close() error
}

// Config DeepSeek 客户端配置。
type Config struct {
	Enabled            bool          // AI 审核开关
	Endpoint           string        // API 基地址，默认 https://api.deepseek.com
	APIKey             string        // API 密钥（必填）
	Model              string        // 模型名，默认 deepseek-chat
	Timeout            time.Duration // 单次请求超时，默认 5s
	AutoApproveScore   float64       // 自动放行阈值，默认 0.85
	MinScore           float64       // 最低分门槛，低于此直接丢弃，默认 0.5
	MaxContextChars    int           // 传给 AI 的文本上限，默认 4000
}

// normalize 补齐默认值。
func (c *Config) normalize() {
	if c.Endpoint == "" {
		c.Endpoint = "https://api.deepseek.com"
	}
	if c.Model == "" {
		c.Model = "deepseek-chat"
	}
	if c.Timeout <= 0 {
		c.Timeout = 5 * time.Second
	}
	if c.AutoApproveScore <= 0 {
		c.AutoApproveScore = 0.85
	}
	if c.MinScore <= 0 {
		c.MinScore = 0.5
	}
	if c.MaxContextChars <= 0 {
		c.MaxContextChars = 4000
	}
	// 规范化 Endpoint：去掉末尾 /，后续统一拼 /v1/chat/completions
	c.Endpoint = strings.TrimRight(c.Endpoint, "/")
}

// deepseekClient DeepSeek REST 实现。
type deepseekClient struct {
	cfg    Config
	client *http.Client
	logger *slog.Logger
}

// NewDeepSeek 创建 DeepSeek 客户端。
// cfg.Enabled=false 或 APIKey 为空时返回 noop 实现（直接放行）。
func NewDeepSeek(cfg Config, logger *slog.Logger) Highlighter {
	cfg.normalize()
	if !cfg.Enabled || cfg.APIKey == "" {
		if logger != nil {
			logger.Info("AI 高光审核未启用（enabled=false 或缺少 APIKey），降级为 noop 直接放行")
		}
		return &noopHighlighter{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &deepseekClient{
		cfg: cfg,
		client: &http.Client{
			Timeout: cfg.Timeout,
		},
		logger: logger,
	}
}

// noopHighlighter AI 关闭时的直接放行实现。
type noopHighlighter struct{}

func (noopHighlighter) Judge(_ context.Context, _ JudgeInput) (JudgeResult, error) {
	return JudgeResult{Accepted: true, Score: 1.0, Reason: "AI 未启用，放行"}, nil
}
func (noopHighlighter) Close() error { return nil }

// Judge 执行 DeepSeek 高光判定。
func (d *deepseekClient) Judge(ctx context.Context, input JudgeInput) (JudgeResult, error) {
	payload := buildChatPayload(d.cfg, input)
	body, err := json.Marshal(payload)
	if err != nil {
		return JudgeResult{}, fmt.Errorf("序列化请求失败: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.cfg.Endpoint+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return JudgeResult{}, fmt.Errorf("构造请求失败: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+d.cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := d.client.Do(req)
	if err != nil {
		return JudgeResult{}, fmt.Errorf("DeepSeek 请求失败: %w", err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode != http.StatusOK {
		return JudgeResult{}, fmt.Errorf("DeepSeek 返回非 200: %d, body=%s", resp.StatusCode, string(raw))
	}

	var chatResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Model string `json:"model"`
	}
	if err := json.Unmarshal(raw, &chatResp); err != nil {
		return JudgeResult{}, fmt.Errorf("解析响应失败: %w", err)
	}
	if len(chatResp.Choices) == 0 {
		return JudgeResult{}, fmt.Errorf("DeepSeek 返回空 choices")
	}

	result := parseJudgeResult(chatResp.Choices[0].Message.Content)
	result.RawModel = chatResp.Model

	// 基于分数和阈值给出最终判定
	result.Accepted = result.Score >= d.cfg.AutoApproveScore
	return result, nil
}

// Close 释放资源（当前复用 http.Client，无额外资源）。
func (d *deepseekClient) Close() error { return nil }

// parseJudgeResult 从 AI 返回文本中解析出 JudgeResult。
// AI 被要求返回 JSON，但偶尔会包裹 markdown code fence，需要容错。
func parseJudgeResult(content string) JudgeResult {
	// 去掉可能的 ```json ... ``` 包裹
	s := content
	if i := indexOf(s, "```json"); i >= 0 {
		s = s[i+7:]
		if j := indexOf(s, "```"); j >= 0 {
			s = s[:j]
		}
	}
	s = trimSpace(s)

	var r JudgeResult
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		// 解析失败时保守处理：不自动放行，让调用方入队等人工
		return JudgeResult{
			Accepted:     false,
			Score:        0,
			Reason:       fmt.Sprintf("AI 返回无法解析: %s", truncate(content, 200)),
			SuggestedEnd: 0,
		}
	}
	return r
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\n' || s[start] == '\r' || s[start] == '\t') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\n' || s[end-1] == '\r' || s[end-1] == '\t') {
		end--
	}
	return s[start:end]
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
