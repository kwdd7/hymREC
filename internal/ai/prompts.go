package ai

import (
	"fmt"
	"strings"
)

// buildChatPayload 构造 DeepSeek Chat Completions 请求体。
func buildChatPayload(cfg Config, input JudgeInput) map[string]any {
	systemPrompt := systemPromptTemplate()
	userPrompt := fmt.Sprintf(userPromptTemplate(),
		input.LiveTitle,
		input.TriggerSource,
		input.TriggerKeyword,
		input.TriggerLevel,
		truncate(input.ContextBefore, cfg.MaxContextChars/2),
		truncate(input.Text, cfg.MaxContextChars/4),
		formatDanmaku(input.DanmakuRecent, cfg.MaxContextChars/4),
	)

	return map[string]any{
		"model": cfg.Model,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
		"temperature":     0.3,
		"response_format": map[string]string{"type": "json_object"},
	}
}

// systemPromptTemplate 系统 prompt，定义 AI 角色与高光类型。
func systemPromptTemplate() string {
	return `你是一名"虚拟主播直播高光筛选助手"。你的任务是基于主播的 ASR 语音转录文本 + 弹幕上下文，判断当前片段是否构成值得单独切片的"高光"。

高光类型（满足任一类即可）：
  1. 情绪爆发：主播明显激动、大笑、落泪、惊呼、破防、整活
  2. 金句/名场面：说出有传播潜力的话，或完成精彩游戏操作
  3. 粉丝互动高潮：弹幕爆发式集中、主播回应粉丝、有应援节奏
  4. 话题高潮：讨论进入白热化、有反转/爆点
  5. 主播首次提及关键词/话题：新话题切入的起点

非高光（score 应低）：
  - 关键词被误触发（如"星瞳"只是在念"瞳孔"）
  - 主播在念/读公告、广告、开场白
  - 平淡的寒暄、吃饭、喝水、调设备
  - 弹幕是重复刷梗但主播未回应

输出严格为 JSON，字段：
  score: 0~1 的浮点数。0.85+ 表示非常确定值得切片；0.5 以下为非高光；中间分数需要人工判断。
  reason: 一句话中文，说明判定依据（哪一类高光 / 为什么不是）。
  suggested_end: 建议片段持续秒数（基于当前上下文判断，0 表示无建议）。`
}

// userPromptTemplate 用户 prompt 模板，用占位符 %s。
// 顺序：live_title, trigger_source, keyword, level, context_before, current_text, danmaku
func userPromptTemplate() string {
	return `直播间标题：%s
触发来源：%s（关键词 %s，层级 %s）

--- 当前 ASR 文本（增量）---
%s

--- 上下文（前 30~60 秒 ASR 累计）---
%s

--- 最近弹幕 ---
%s

请判定：当前片段是否值得切片？输出 JSON。`
}

// formatDanmaku 把弹幕列表格式化为多行文本。
func formatDanmaku(items []string, maxChars int) string {
	if len(items) == 0 {
		return "（暂无弹幕）"
	}
	var b strings.Builder
	count := 0
	for _, d := range items {
		line := fmt.Sprintf("- %s\n", d)
		if b.Len()+len(line) > maxChars {
			break
		}
		b.WriteString(line)
		count++
	}
	if count == 0 {
		return "（弹幕过长被截断）"
	}
	return strings.TrimRight(b.String(), "\n")
}
