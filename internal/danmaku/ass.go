package danmaku

import (
	"fmt"
	"io"
	"strings"
	"time"
)

// AssWriter 生成 ASS（Advanced SubStation Alpha）字幕文件。
//
// 为什么选 ASS：
//  1. 纯文本格式，易于生成
//  2. 原生支持飘动弹幕（\move(x1,y1,x2,y2) tag）
//  3. VLC / PotPlayer / MPV / MPC-HC 全部支持
//  4. 可直接作为 video 的 sidecar（同名 .ass 自动加载）
//
// 这里只生成"滚动字幕"（从右往左飘），是 B 站弹幕最常见的样式。
// 可扩展顶部固定弹幕、底部弹幕、彩色弹幕。

// AssHeader 写入 ASS 文件头（[Script Info] + [V4+ Styles]）。
// resolution 是视频分辨率，决定弹幕活动区域。
func AssHeader(w io.Writer, resolution string) {
	if resolution == "" {
		resolution = "1920x1080"
	}
	fmt.Fprint(w, `[Script Info]
ScriptType: v4.00+
PlayResX: 1920
PlayResY: 1080
WrapStyle: 0
ScaledBorderAndShadow: yes

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,Microsoft YaHei,32,&H00FFFFFF,&H000000FF,&H00000000,&H80000000,-1,0,0,0,100,100,0,0,1,2,0,8,0,0,0,1
Style: Scroll,Microsoft YaHei,32,&H00FFFFFF,&H000000FF,&H00000000,&H80000000,-1,0,0,0,100,100,0,0,1,2,0,8,0,0,0,1
Style: Top,Microsoft YaHei,32,&H00FFFFFF,&H000000FF,&H00000000,&H80000000,-1,0,0,0,100,100,0,0,1,2,0,8,0,0,0,1
Style: Bottom,Microsoft YaHei,32,&H00FFFFFF,&H000000FF,&H00000000,&H80000000,-1,0,0,0,100,100,0,0,1,2,0,2,0,0,0,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
`)
	_ = resolution // 预留给自定义分辨率时使用
}

// AssTime 把 duration 转成 ASS 时间戳格式 H:MM:SS.CC。
// ASS 时间戳小时只允许 0-9，超过要进位到分钟（ASS 限制）。
func AssTime(d time.Duration) string {
	total := int64(d / time.Hour)
	hours := int(total)
	if hours > 9 {
		hours = 9
	}
	minutes := int(d.Minutes()) % 60
	seconds := int(d.Seconds()) % 60
	centisecs := int(d.Milliseconds()/10) % 100
	return fmt.Sprintf("%d:%02d:%02d.%02d", hours, minutes, seconds, centisecs)
}

// AssEscape 转义 ASS Dialogue 里需要特殊处理的字符。
// ASS 中 \N 是硬换行，{...} 是 override tag 块。
func AssEscape(s string) string {
	// ASS 里 { 和 } 是控制符，直接出现会被当作 tag 块
	s = strings.ReplaceAll(s, "{", "{{")
	s = strings.ReplaceAll(s, "}", "}}")
	return s
}

// AssScrollDialogue 生成一条"从右往左滚动"弹幕 Dialogue。
//
// start/end 是相对于切片开头的时间。
// y 是弹幕的初始 Y 坐标（每条弹幕错开避免重叠，典型值 30~600）。
// scrollDur 是弹幕跨屏总时长（3.5s 是 B 站标准，可根据弹幕长度动态调整）。
//
// ASS 格式：
//
//	Dialogue: 0,Start,End,Scroll,,0,0,0,,{\move(X1,Y1,X2,Y2)\an8}Text
//
// X1/Y1 = 起始坐标，X2/Y2 = 结束坐标（负 X 表示移出屏幕左边）。
// \an8 = 顶部对齐。
func AssScrollDialogue(w io.Writer, start, end time.Duration, y int, text string) {
	s := strings.TrimSpace(text)
	if s == "" {
		return
	}
	// 估算弹幕宽度：每个汉字约等于 1 个字符宽度，英文 0.5
	// 简单起见：按 32px 字号 + 等宽估计
	width := 32 * len([]rune(s))

	// 起始 X 在屏幕右侧约 20px 处，结束 X 为屏幕左外
	startX := 1920 + 20
	endX := -(width + 40) // 弹幕完全移出屏幕左边
	startY := y
	endY := y // 水平直线

	fmt.Fprintf(w, "Dialogue: 0,%s,%s,Scroll,,0,0,0,,{\\move(%d,%d,%d,%d)\\an8}%s\n",
		AssTime(start), AssTime(end),
		startX, startY, endX, endY,
		AssEscape(s),
	)
}

// AssTextLines 把一段弹幕文本数组生成多条 Dialogue 行（不关心 Y 坐标和时间分配）。
// 供单元测试用。
func AssTextLines(lines []string) []string {
	out := make([]string, 0, len(lines))
	for i, text := range lines {
		y := 40 + (i%12)*50 // 12 行轨道错开
		out = append(out, fmt.Sprintf(
			"Dialogue: 0,0:00:00.00,0:00:03.50,Scroll,,0,0,0,,{\\move(1940,%d,-200,%d)\\an8}%s",
			y, y, AssEscape(text)))
	}
	return out
}
