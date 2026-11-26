package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNoopHighlighter_AlwaysPass(t *testing.T) {
	noop := &noopHighlighter{}
	for _, name := range []string{"", "hello", "任何文本"} {
		r, err := noop.Judge(context.Background(), JudgeInput{Text: name})
		if err != nil {
			t.Fatalf("noop 不应报错: %v", err)
		}
		if !r.Accepted {
			t.Errorf("noop 应始终放行, text=%q", name)
		}
		if r.Score != 1.0 {
			t.Errorf("noop score 应为 1.0, 实际 %v", r.Score)
		}
	}
	if err := noop.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestNewDeepSeek_WithoutAPIKey_ReturnsNoop(t *testing.T) {
	cfg := Config{Enabled: true} // APIKey 为空
	h := NewDeepSeek(cfg, nil)
	if _, ok := h.(*noopHighlighter); !ok {
		t.Errorf("无 APIKey 时应返回 noop, 实际类型 %T", h)
	}

	cfg2 := Config{Enabled: false, APIKey: "sk-xxx"}
	h2 := NewDeepSeek(cfg2, nil)
	if _, ok := h2.(*noopHighlighter); !ok {
		t.Errorf("Enabled=false 时应返回 noop, 实际类型 %T", h2)
	}
}

func TestDeepSeek_Judge_HappyPath(t *testing.T) {
	// 搭一个本地 mock server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 验证鉴权 header
		if r.Header.Get("Authorization") != "Bearer sk-test-key" {
			t.Errorf("Authorization header 不对: %s", r.Header.Get("Authorization"))
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("Content-Type 不对")
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": `{"score": 0.92, "reason": "主播情绪爆发，值得切片", "suggested_end": 60}`}},
			},
			"model": "deepseek-chat",
		})
	}))
	defer server.Close()

	h := NewDeepSeek(Config{
		Enabled:          true,
		Endpoint:         server.URL, // 不经过 /v1/chat/completions 也没关系，我们会拼
		APIKey:           "sk-test-key",
		Model:            "deepseek-chat",
		Timeout:          3 * time.Second,
		AutoApproveScore: 0.85,
	}, nil)

	result, err := h.Judge(context.Background(), JudgeInput{
		Text:           "我靠！这也太牛了吧！",
		TriggerKeyword: "太牛了",
		TriggerLevel:   "T1",
		ContextBefore:  "主播刚打完一局游戏，弹幕已经刷起来了",
		DanmakuRecent:  []string{"太牛了", "666", "冲冲冲"},
		TriggerSource:  "asr",
		LiveTitle:      "今晚和大家玩个痛快",
	})
	if err != nil {
		t.Fatalf("Judge 失败: %v", err)
	}
	if !result.Accepted {
		t.Errorf("score=0.92 >= AutoApproveScore=0.85 应放行, 实际 Accepted=%v", result.Accepted)
	}
	if result.Score != 0.92 {
		t.Errorf("score 应为 0.92, 实际 %v", result.Score)
	}
	if result.SuggestedEnd != 60 {
		t.Errorf("suggested_end 应为 60, 实际 %v", result.SuggestedEnd)
	}
}

func TestDeepSeek_Judge_ScoreBelowAutoApprove_Defers(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": `{"score": 0.65, "reason": "有点意思但不确定是不是高光"}`}},
			},
		})
	}))
	defer server.Close()

	h := NewDeepSeek(Config{
		Enabled:          true,
		Endpoint:         server.URL,
		APIKey:           "sk-test-key",
		AutoApproveScore: 0.85,
	}, nil)

	result, err := h.Judge(context.Background(), JudgeInput{Text: "嗯...好的"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Accepted {
		t.Errorf("score=0.65 < AutoApproveScore=0.85 不应自动放行")
	}
}

func TestDeepSeek_Judge_ErrorHandling(t *testing.T) {
	// 非 200
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error": "invalid key"}`))
	}))
	defer server.Close()

	h := NewDeepSeek(Config{
		Enabled:  true,
		Endpoint: server.URL,
		APIKey:   "bad-key",
	}, nil)
	_, err := h.Judge(context.Background(), JudgeInput{Text: "hi"})
	if err == nil {
		t.Fatal("非 200 应返回 error")
	}
}

func TestParseJudgeResult_CodeFence(t *testing.T) {
	content := "```json\n{\"score\":0.8,\"reason\":\"ok\"}\n```"
	result := parseJudgeResult(content)
	if result.Score != 0.8 {
		t.Errorf("code fence 解析失败, score=%v", result.Score)
	}
	if result.Reason != "ok" {
		t.Errorf("reason 解析失败, reason=%q", result.Reason)
	}
}

func TestParseJudgeResult_InvalidJSON(t *testing.T) {
	result := parseJudgeResult("我觉得可以")
	if result.Score != 0 {
		t.Errorf("非法 JSON 时 score 应 0, 实际 %v", result.Score)
	}
	if result.Accepted {
		t.Errorf("非法 JSON 时不应自动接受")
	}
}
