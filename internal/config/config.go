// Package config 定义关键词触发录制系统的配置结构，
// 支持 YAML 文件加载与命令行覆盖（见 cmd/hymREC/main.go）。
package config

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// Default 返回一份带默认值的配置；未在 YAML 中出现的字段由 fillDefaults 补齐。
func Default() *Config {
	return &Config{
		RoomID:            21452505,
		LiveCheckInterval: 60 * time.Second,
		Quality:           10000,
		Platform:          "web", // web -> flv 直写；h5 -> m3u8（HLS）
		StreamRetryDelay:  5 * time.Second,

		SampleRate:        16000,
		ChunkMS:           600,
		RingBufferSeconds: 90,

		ASR: ASRConfig{
			Type:      "funasr-ws", // none | funasr-ws
			Endpoint:  "ws://127.0.0.1:10095",
			Mode:      "2pass",
			ChunkSize: []int{0, 10, 5},
			WavName:   "hymREC_live",
			Hotwords:  defaultHotwords(),
		},

		VAD: VADConfig{
			Enabled:         true,
			EnergyThreshold: 500.0,
		},

		Keyword: KeywordConfig{
			StopDelaySeconds: 120,
			CooldownSeconds:  5,
			T2Threshold:      0.75,
			T3CooccurWindow:  30.0,
			T1:               []string{"星瞳", "XingTong", "XT"},
			T2:               []string{"小星星", "瞳子", "瞳宝", "星瞳酱"},
			T3:               []string{"腾讯大小姐", "CDD", "虚无", "云之彼端", "深月的风吟鸟唱", "邻家女孩", "瞳工"},
			T4:               []string{"不是星瞳", "星瞳的黑称"},
		},

		Danmaku: DanmakuConfig{
			Enabled:          true,
			Keywords:         []string{"星瞳", "瞳", "XT", "小星星"},
			DensityThreshold: 5,
			WindowSeconds:    30,
			ConfirmDelay:     2 * time.Second,
		},

		Recorder: RecorderConfig{
			OutputDir:           "./recordings",
			VideoBufferDir:      "./video_buffer",
			VideoKeepMinutes:    5,
			VideoSegmentSeconds: 10,
			MergeFormat:         "ts", // ts 直接拼接；mp4 需要 ffmpeg 转封装
			FilenamePrefix:      "hym_clip",
			FFmpegPath:          "ffmpeg",
		},

		Web: WebConfig{
			Enabled: true,
			Listen:  "127.0.0.1:8080",
		},

		AI: AIConfig{
			Enabled:          false, // 默认关闭；用户在 config.yaml 里填 api_key 后开启
			Endpoint:         "https://api.deepseek.com",
			Model:            "deepseek-chat",
			Timeout:          5 * time.Second,
			AutoApproveScore: 0.85,
			MinScore:         0.5,
			MaxContextChars:  4000,
		},

		LogLevel: "info",
	}
}

// Config 顶层配置。
type Config struct {
	// RoomID 目标直播间号（支持短号，内部会自动解析为真实房间号）。
	RoomID int `yaml:"room_id"`
	// LiveCheckInterval 开播检测轮询间隔。
	LiveCheckInterval time.Duration `yaml:"live_check_interval"`
	// Quality 画质，10000 为原画。
	Quality int `yaml:"quality"`
	// Platform 拉流平台：web 返回 FLV（可直写），h5 返回 m3u8（HLS）。
	Platform string `yaml:"platform"`
	// StreamRetryDelay 流中断后的重连等待时间。
	StreamRetryDelay time.Duration `yaml:"stream_retry_delay"`

	// SampleRate ASR 采样率（Hz），默认 16000。
	SampleRate int `yaml:"sample_rate"`
	// ChunkMS 每个音频块时长（毫秒），默认 600。
	ChunkMS int `yaml:"chunk_ms"`
	// RingBufferSeconds 音频环形缓冲回溯时长（秒），默认 90 秒。
	RingBufferSeconds int `yaml:"ring_buffer_seconds"`

	ASR      ASRConfig      `yaml:"asr"`
	VAD      VADConfig      `yaml:"vad"`
	Keyword  KeywordConfig  `yaml:"keyword"`
	Danmaku  DanmakuConfig  `yaml:"danmaku"`
	Recorder RecorderConfig `yaml:"recorder"`
	Web      WebConfig      `yaml:"web"`
	AI       AIConfig       `yaml:"ai"`

	// LogLevel 日志级别：debug | info | warn | error。
	LogLevel string `yaml:"log_level"`
}

// ASRConfig 语音识别引擎配置。
type ASRConfig struct {
	// Type 识别引擎类型：none（关闭，仅弹幕触发）或 funasr-ws（FunASR 流式，默认）。
	Type string `yaml:"type"`
	// Endpoint FunASR WebSocket 服务地址，如 ws://127.0.0.1:10095。
	Endpoint string `yaml:"endpoint"`
	// Mode FunASR 模式：2pass（推荐）。
	Mode string `yaml:"mode"`
	// ChunkSize FunASR chunk 大小 [encoder, decoder, offset]。
	ChunkSize []int `yaml:"chunk_size"`
	// WavName 传给 FunASR 的音频名，用于日志区分。
	WavName string `yaml:"wav_name"`
	// Hotwords 热词表，键为热词，值为权重（T1/T2 建议 5，T3 建议 3-4）。
	Hotwords map[string]int `yaml:"hotwords"`
}

// VADConfig 静音检测配置（基于能量阈值）。
type VADConfig struct {
	Enabled bool `yaml:"enabled"`
	// EnergyThreshold RMS 能量阈值，低于该值视为静音并跳过 ASR。
	EnergyThreshold float64 `yaml:"energy_threshold"`
}

// KeywordConfig 层级关键词配置（T1 精确 / T2 模糊 / T3 联合 / T4 否定）。
type KeywordConfig struct {
	// StopDelaySeconds 停止延迟：关键词停止出现 N 秒后结束录制。
	StopDelaySeconds int `yaml:"stop_delay_seconds" json:"stop_delay_seconds"`
	// CooldownSeconds 冷却时间：同一会话内两次触发的最小间隔。
	CooldownSeconds int `yaml:"cooldown_seconds" json:"cooldown_seconds"`
	// T2Threshold T2 模糊匹配阈值（0-1），越高越严格。
	T2Threshold float64 `yaml:"t2_threshold" json:"t2_threshold"`
	// T3CooccurWindow T3 梗词与 T1/T2 的联合触发时间窗口（秒）。
	T3CooccurWindow float64 `yaml:"t3_cooccur_window" json:"t3_cooccur_window"`

	T1 []string `yaml:"t1" json:"t1"`
	T2 []string `yaml:"t2" json:"t2"`
	T3 []string `yaml:"t3" json:"t3"`
	T4 []string `yaml:"t4" json:"t4"`
}

// DanmakuConfig 弹幕辅助触发配置。
type DanmakuConfig struct {
	Enabled bool `yaml:"enabled"`
	// Keywords 参与密度统计的弹幕关键词。
	Keywords []string `yaml:"keywords"`
	// DensityThreshold 窗口内含关键词弹幕条数达到该值即触发。
	DensityThreshold int `yaml:"density_threshold"`
	// WindowSeconds 密度统计滑动窗口（秒）。
	WindowSeconds int `yaml:"window_seconds"`
	// ConfirmDelay 弹幕触发后的确认延迟，用于降低误触发。
	ConfirmDelay time.Duration `yaml:"confirm_delay"`

	// === 弹幕 sidecar（独立字幕文件）===
	// Sidecar 录制切片时同步导出弹幕 sidecar 文件（.ass 飘动字幕 + .json 结构化）。
	Sidecar bool `yaml:"sidecar"`
	// SidecarKeepMinutes 弹幕滑窗保留时长（分钟），需 ≥ 最大切片时长（fallback_minutes）。
	SidecarKeepMinutes int `yaml:"sidecar_keep_minutes"`
}

// RecorderConfig 录制输出配置。
type RecorderConfig struct {
	// OutputDir 最终切片输出目录。
	OutputDir string `yaml:"output_dir"`
	// VideoBufferDir 视频环形缓冲（TS 分段）目录。
	VideoBufferDir string `yaml:"video_buffer_dir"`
	// VideoKeepMinutes 视频缓冲保留时长（分钟）。
	VideoKeepMinutes int `yaml:"video_keep_minutes"`
	// VideoSegmentSeconds 每个 TS 分段时长（秒）。
	VideoSegmentSeconds int `yaml:"video_segment_seconds"`
	// MergeFormat 片段合并输出格式：ts（直接 concat）或 mp4（ffmpeg 转封装）。
	MergeFormat string `yaml:"merge_format"`
	// FilenamePrefix 输出文件名前缀。
	FilenamePrefix string `yaml:"filename_prefix"`
	// FFmpegPath ffmpeg 可执行文件路径。
	FFmpegPath string `yaml:"ffmpeg_path"`

	// ============ 录制模式 ============
	// ContinuousMode 开播即录模式：不等待关键词/弹幕触发，开播后立即录制。
	ContinuousMode bool `yaml:"continuous_mode"`
	// SegmentMinutes 简单分段模式下每个切片的时长（分钟），TopicMode=false 时使用。
	SegmentMinutes int `yaml:"segment_minutes"`

	// ============ L1 话题签名漂移检测 ============
	// TopicMode 开启话题检测切片：开播即录 + 话题切换时自动分段 + FallbackMinutes 兜底。
	TopicMode bool `yaml:"topic_mode"`
	// TopicWindowSeconds 话题签名的滑动窗口（秒），窗口内的弹幕+ASR 文本用于计算当前话题。
	TopicWindowSeconds int `yaml:"topic_window_seconds"`
	// TopicTopK 话题签名取高频词前 K 个。
	TopicTopK int `yaml:"topic_top_k"`
	// TopicShiftThreshold 话题切换阈值（Jaccard 相似度 ≤ 该值时判定为话题漂移）。
	TopicShiftThreshold float64 `yaml:"topic_shift_threshold"`
	// FallbackMinutes 兜底强制切片时长（分钟），避免长时间无话题变化时录成巨大一片。
	FallbackMinutes int `yaml:"fallback_minutes"`
}

// WebConfig 监控面板配置。
type WebConfig struct {
	// Enabled 是否启动网页控制台。
	Enabled bool `yaml:"enabled" json:"enabled"`
	// Listen 监听地址；默认只监听本机回环地址，需要远程访问时改为 0.0.0.0:8080。
	Listen string `yaml:"listen" json:"listen"`
}

// AIConfig DeepSeek 高光语义检测配置。
// 作用：对关键词/弹幕触发的片段做二次审核，把"命中就切"升级为"理解内容再挑片段"。
//
// 判定流程：
//   1. 关键词/弹幕正常触发 → 调用 DeepSeek API 判定语义高光分数
//   2. score >= AutoApproveScore → 自动放行，直接开始录制
//   3. MinScore <= score < AutoApproveScore → 入队等人工在监控面板确认
//   4. score < MinScore → 直接丢弃
//
// API 调用失败时降级为"直接放行"，不阻塞主触发链路。
type AIConfig struct {
	// Enabled 是否启用 AI 审核；默认 false（关闭时等价老行为：命中即切）。
	Enabled bool `yaml:"enabled" json:"enabled"`
	// Endpoint DeepSeek API 基地址，默认 https://api.deepseek.com。
	Endpoint string `yaml:"endpoint" json:"endpoint"`
	// APIKey DeepSeek API 密钥（启用时必填）。
	APIKey string `yaml:"api_key" json:"-"`
	// Model 使用的模型，默认 deepseek-chat。
	Model string `yaml:"model" json:"model"`
	// Timeout 单次 AI 请求超时；超时后降级为直接放行。
	Timeout time.Duration `yaml:"timeout" json:"timeout"`
	// AutoApproveScore 自动放行阈值，0-1；>= 此分数直接触发录制。
	AutoApproveScore float64 `yaml:"auto_approve_score" json:"auto_approve_score"`
	// MinScore 最低分门槛；< 此分数直接丢弃不切片。
	MinScore float64 `yaml:"min_score" json:"min_score"`
	// MaxContextChars 传给 AI 的最大文本字符数（含 prompt），超了会截断。
	MaxContextChars int `yaml:"max_context_chars" json:"max_context_chars"`
}

// Load 从文件读取配置；文件不存在时返回默认配置。
// 相对路径会先按工作目录解析，再按可执行文件所在目录解析。
func Load(path string) (*Config, error) {
	cfg := Default()
	if path == "" {
		return cfg, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, fmt.Errorf("读取配置文件失败: %w", err)
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("解析配置文件失败: %w", err)
	}
	cfg.fillDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// fillDefaults 用默认值补齐未设置的字段。
func (c *Config) fillDefaults() {
	d := Default()
	if c.SampleRate == 0 {
		c.SampleRate = d.SampleRate
	}
	if c.ChunkMS == 0 {
		c.ChunkMS = d.ChunkMS
	}
	if c.RingBufferSeconds == 0 {
		c.RingBufferSeconds = d.RingBufferSeconds
	}
	if c.LiveCheckInterval == 0 {
		c.LiveCheckInterval = d.LiveCheckInterval
	}
	if c.StreamRetryDelay == 0 {
		c.StreamRetryDelay = d.StreamRetryDelay
	}
	if c.Quality == 0 {
		c.Quality = d.Quality
	}
	if c.Platform == "" {
		c.Platform = d.Platform
	}
	if c.ASR.Type == "" {
		c.ASR.Type = d.ASR.Type
	}
	if c.ASR.Endpoint == "" {
		c.ASR.Endpoint = d.ASR.Endpoint
	}
	if c.ASR.Mode == "" {
		c.ASR.Mode = d.ASR.Mode
	}
	if c.ASR.WavName == "" {
		c.ASR.WavName = d.ASR.WavName
	}
	if len(c.ASR.ChunkSize) != 3 {
		c.ASR.ChunkSize = d.ASR.ChunkSize
	}
	if c.VAD.EnergyThreshold <= 0 {
		c.VAD.EnergyThreshold = d.VAD.EnergyThreshold
	}
	if c.Keyword.StopDelaySeconds == 0 {
		c.Keyword.StopDelaySeconds = d.Keyword.StopDelaySeconds
	}
	if c.Keyword.CooldownSeconds == 0 {
		c.Keyword.CooldownSeconds = d.Keyword.CooldownSeconds
	}
	if c.Keyword.T2Threshold == 0 {
		c.Keyword.T2Threshold = d.Keyword.T2Threshold
	}
	if c.Keyword.T3CooccurWindow == 0 {
		c.Keyword.T3CooccurWindow = d.Keyword.T3CooccurWindow
	}
	if c.Keyword.T1 == nil {
		c.Keyword.T1 = d.Keyword.T1
	}
	if c.Keyword.T2 == nil {
		c.Keyword.T2 = d.Keyword.T2
	}
	if c.Keyword.T3 == nil {
		c.Keyword.T3 = d.Keyword.T3
	}
	if c.Keyword.T4 == nil {
		c.Keyword.T4 = d.Keyword.T4
	}
	if c.Danmaku.DensityThreshold == 0 {
		c.Danmaku.DensityThreshold = d.Danmaku.DensityThreshold
	}
	if c.Danmaku.WindowSeconds == 0 {
		c.Danmaku.WindowSeconds = d.Danmaku.WindowSeconds
	}
	if c.Danmaku.ConfirmDelay == 0 {
		c.Danmaku.ConfirmDelay = d.Danmaku.ConfirmDelay
	}
	if c.Danmaku.Keywords == nil {
		c.Danmaku.Keywords = d.Danmaku.Keywords
	}
	if c.Recorder.OutputDir == "" {
		c.Recorder.OutputDir = d.Recorder.OutputDir
	}
	if c.Recorder.VideoBufferDir == "" {
		c.Recorder.VideoBufferDir = d.Recorder.VideoBufferDir
	}
	if c.Recorder.VideoKeepMinutes == 0 {
		c.Recorder.VideoKeepMinutes = d.Recorder.VideoKeepMinutes
	}
	if c.Recorder.VideoSegmentSeconds == 0 {
		c.Recorder.VideoSegmentSeconds = d.Recorder.VideoSegmentSeconds
	}
	if c.Recorder.MergeFormat == "" {
		c.Recorder.MergeFormat = d.Recorder.MergeFormat
	}
	if c.Recorder.FilenamePrefix == "" {
		c.Recorder.FilenamePrefix = d.Recorder.FilenamePrefix
	}
	if c.Recorder.FFmpegPath == "" {
		c.Recorder.FFmpegPath = d.Recorder.FFmpegPath
	}
	if c.Web.Listen == "" {
		c.Web.Listen = d.Web.Listen
	}
	if c.LogLevel == "" {
		c.LogLevel = d.LogLevel
	}
	if c.ASR.Hotwords == nil {
		c.ASR.Hotwords = d.ASR.Hotwords
	}
	// AI 默认值补齐：enabled 保持用户选择（默认 false），其余字段按需补默认
	if c.AI.Endpoint == "" {
		c.AI.Endpoint = d.AI.Endpoint
	}
	if c.AI.Model == "" {
		c.AI.Model = d.AI.Model
	}
	if c.AI.Timeout == 0 {
		c.AI.Timeout = d.AI.Timeout
	}
	if c.AI.AutoApproveScore == 0 {
		c.AI.AutoApproveScore = d.AI.AutoApproveScore
	}
	if c.AI.MinScore == 0 {
		c.AI.MinScore = d.AI.MinScore
	}
	if c.AI.MaxContextChars == 0 {
		c.AI.MaxContextChars = d.AI.MaxContextChars
	}
}

// Validate 校验配置合法性。
func (c *Config) Validate() error {
	if c.RoomID <= 0 {
		return fmt.Errorf("room_id 必须为正整数")
	}
	if c.Platform != "web" && c.Platform != "h5" {
		return fmt.Errorf("platform 仅支持 web(flv) 或 h5(m3u8)，当前: %q", c.Platform)
	}
	if c.SampleRate <= 0 {
		return fmt.Errorf("sample_rate 必须为正整数")
	}
	if c.ChunkMS <= 0 {
		return fmt.Errorf("chunk_ms 必须为正整数")
	}
	if c.RingBufferSeconds <= 0 {
		return fmt.Errorf("ring_buffer_seconds 必须为正整数")
	}
	switch c.ASR.Type {
	case "none", "funasr-ws":
	default:
		return fmt.Errorf("asr.type 仅支持 none|funasr-ws，当前: %q", c.ASR.Type)
	}
	if c.Keyword.T2Threshold <= 0 || c.Keyword.T2Threshold > 1 {
		return fmt.Errorf("keyword.t2_threshold 必须在 (0,1] 区间")
	}
	if c.Recorder.MergeFormat != "ts" && c.Recorder.MergeFormat != "mp4" {
		return fmt.Errorf("recorder.merge_format 仅支持 ts|mp4，当前: %q", c.Recorder.MergeFormat)
	}
	if c.Recorder.VideoSegmentSeconds <= 0 {
		return fmt.Errorf("recorder.video_segment_seconds 必须为正整数")
	}
	// 视频缓冲保留时长必须覆盖回溯窗口与一个完整分段，否则切片开头会缺内容
	need := time.Duration(c.RingBufferSeconds+c.Recorder.VideoSegmentSeconds) * time.Second
	if keep := time.Duration(c.Recorder.VideoKeepMinutes) * time.Minute; keep < need {
		return fmt.Errorf("recorder.video_keep_minutes（%d 分钟）不足以覆盖 ring_buffer_seconds(%d 秒) + video_segment_seconds(%d 秒)，至少需要 %d 分钟",
			c.Recorder.VideoKeepMinutes, c.RingBufferSeconds, c.Recorder.VideoSegmentSeconds, int((need+time.Minute-1)/time.Minute))
	}
	if c.Danmaku.Enabled {
		if c.Danmaku.WindowSeconds <= 0 {
			return fmt.Errorf("danmaku.window_seconds 必须为正整数")
		}
		if c.Danmaku.DensityThreshold <= 0 {
			return fmt.Errorf("danmaku.density_threshold 必须为正整数")
		}
		if len(c.Danmaku.Keywords) == 0 {
			return fmt.Errorf("danmaku.enabled 为 true 时 danmaku.keywords 不能为空")
		}
	}
	if c.AI.Enabled {
		if c.AI.APIKey == "" {
			return fmt.Errorf("ai.enabled 为 true 时 ai.api_key 不能为空")
		}
		if c.AI.Endpoint == "" {
			return fmt.Errorf("ai.endpoint 不能为空")
		}
		if c.AI.Timeout <= 0 {
			return fmt.Errorf("ai.timeout 必须为正")
		}
		if c.AI.AutoApproveScore < 0 || c.AI.AutoApproveScore > 1 {
			return fmt.Errorf("ai.auto_approve_score 必须在 [0,1] 区间")
		}
		if c.AI.MinScore < 0 || c.AI.MinScore > 1 {
			return fmt.Errorf("ai.min_score 必须在 [0,1] 区间")
		}
		if c.AI.MinScore >= c.AI.AutoApproveScore {
			return fmt.Errorf("ai.min_score 必须小于 ai.auto_approve_score（需要留出人工审核灰区）")
		}
	}
	return nil
}

// ChunkSamples 返回每个音频块的采样点数。
func (c *Config) ChunkSamples() int {
	return c.SampleRate * c.ChunkMS / 1000
}

func defaultHotwords() map[string]int {
	return map[string]int{
		"星瞳": 5, "小星星": 5,
		"瞳子": 4, "瞳宝": 4, "星瞳酱": 4,
		"腾讯大小姐": 3, "CDD": 3, "虚无": 3,
		"云之彼端": 3, "深月的风吟鸟唱": 3,
		"邻家女孩": 3, "瞳工": 3,
	}
}
