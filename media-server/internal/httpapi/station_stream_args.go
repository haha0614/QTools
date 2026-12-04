package httpapi

// /api/media/sub 与 /api/media/stream 的参数拼装：档位预设、ffmpeg 命令行、起播秒文本、
// SRT -> WebVTT 转换。逐条对齐 Java MediaStreamServiceImpl / MediaTranscodeCommand /
// MediaFileServiceImpl.toVtt，改动这里等于改契约。

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

const (
	vttContentType    = "text/vtt;charset=utf-8" // 无空格：Tomcat 会把 "; " 归一成 ";"，线上 8080 实际输出就是这个形态
	streamContentType = "video/mp4"
	// streamFFmpegDown 与 Java MediaStreamServiceImpl:145 逐字一致
	streamFFmpegDown = "ffmpeg 不可用，无法转码（请配置 qtools.media.ffmpeg / QTOOLS_MEDIA_FFMPEG）"
)

// streamProfile 是一个清晰度档位（Java MediaTranscodeCommand.Profile）。
type streamProfile struct {
	width        int
	height       int
	videoBitrate string
	maxRate      string
	bufSize      string
	audioBitrate string
}

// streamProfiles 是权威档位表（Java MediaStreamServiceImpl:72-74）；q 必须整串命中。
var streamProfiles = map[string]streamProfile{
	"720": {1280, 720, "1500k", "1700k", "3000k", "96k"},
	"480": {854, 480, "700k", "800k", "1500k", "64k"},
	"360": {640, 360, "400k", "450k", "900k", "48k"},
}

func streamProfileOf(q string) (streamProfile, bool) {
	pr, ok := streamProfiles[q]
	return pr, ok
}

// scaleFilter 用 min(iw,W)/min(ih,H) 保证小片源不放大，force_divisible_by=2 满足 yuv420p。
func scaleFilter(pr streamProfile) string {
	return "scale=w='min(iw," + strconv.Itoa(pr.width) + ")':h='min(ih," + strconv.Itoa(pr.height) +
		")':force_original_aspect_ratio=decrease:force_divisible_by=2"
}

// streamArgs 是转码参数表，顺序与 Java MediaTranscodeCommand.build(83-165) 逐项一致
// （返回不含可执行文件本身，交给 exec.CommandContext）。
// 本期固定 libx264：Java 的 auto 会探测 nvenc/qsv 并在失败后回落软件，这里直接走软件。
func streamArgs(file string, pr streamProfile, start string) []string {
	return []string{
		"-hide_banner",
		"-loglevel", "error",
		// -ss 必须在 -i 之前：输入侧快速 seek
		"-ss", start,
		"-i", file,
		"-map", "0:v:0",
		"-map", "0:a:0?", // 问号：没有音轨也允许
		"-sn", "-dn",
		"-vf", scaleFilter(pr),
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-tune", "zerolatency",
		"-pix_fmt", "yuv420p",
		"-b:v", pr.videoBitrate,
		"-maxrate", pr.maxRate,
		"-bufsize", pr.bufSize,
		"-g", "48",
		"-keyint_min", "48",
		"-sc_threshold", "0",
		"-c:a", "aac",
		"-b:a", pr.audioBitrate,
		// 分片 MP4：不落临时文件也能边转边播
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4",
		"pipe:1",
	}
}

// parseStartSec 解析 t（Java MediaStreamServiceImpl.parseStartSec:429-448）：
// 空 / 非数字 / 非有限 / 负数一律 0，否则四舍五入到微秒。
func parseStartSec(t string) float64 {
	text := strings.TrimSpace(t)
	if text == "" {
		return 0
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 {
		return 0
	}
	return math.Round(value*1e6) / 1e6
}

// formatStart 是 -ss 的秒值文本（Java MediaTranscodeCommand.formatStart:174-182）：
// 保留 6 位小数并去掉末尾的 0，整数档位仍输出 "3"。
func formatStart(start float64) string {
	value := start
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		value = 0
	}
	text := strconv.FormatFloat(value, 'f', 6, 64)
	text = strings.TrimRight(text, "0")
	text = strings.TrimSuffix(text, ".")
	if text == "" || text == "-" {
		return "0"
	}
	return text
}

// ------------------------------------------------------------------ SRT -> WebVTT

// isSRTFilename 判定磁盘上的字幕是否按 SRT 解析（Java MediaFileController:359 用真实文件名判）。
func isSRTFilename(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), ".srt")
}

const vttHeader = "WEBVTT"

var (
	timelineRe  = regexp.MustCompile("^\\s*(\\S+)\\s*-->\\s*(\\S+)([\\s\\S]*)$")
	timeFullRe  = regexp.MustCompile("^(\\d{1,3}):(\\d{1,2}):(\\d{1,2})[,.](\\d{1,3})$")
	timeShortRe = regexp.MustCompile("^(\\d{1,3}):(\\d{1,2})[,.](\\d{1,3})$")
)

// toVTT 把字幕文本转成 WebVTT（Java MediaFileServiceImpl.toVtt:725-748）。
func toVTT(text string, srt bool) string {
	source := strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
	source = strings.ReplaceAll(source, "\r", "\n")
	if !srt {
		// 已经是 vtt（或其它文本）时只补头，不做时间轴改写
		if strings.HasPrefix(strings.TrimLeftFunc(source, unicode.IsSpace), vttHeader) {
			return source
		}
		return vttHeader + "\n\n" + source
	}
	cues := make([]string, 0, 16)
	for _, block := range splitBlocks(source) {
		if cue, ok := convertBlock(block); ok {
			cues = append(cues, cue)
		}
	}
	return vttHeader + "\n\n" + strings.Join(cues, "\n\n") + "\n"
}

// splitBlocks 按空行切块，逐行去尾部空白（Java splitBlocks:1071-1094）。
func splitBlocks(source string) [][]string {
	var blocks [][]string
	var current []string
	for _, raw := range strings.Split(source, "\n") {
		line := strings.TrimRight(raw, " \t")
		if line == "" {
			if len(current) > 0 {
				blocks = append(blocks, current)
				current = nil
			}
			continue
		}
		current = append(current, line)
	}
	if len(current) > 0 {
		blocks = append(blocks, current)
	}
	return blocks
}

// convertBlock 把单个字幕块转成 VTT cue；纯 WEBVTT 头返回 ok=false 表示丢弃。
func convertBlock(block []string) (string, bool) {
	start := 0
	// 纯数字序号行 + 下一行含时间轴 => 去掉序号
	if len(block) > 1 && isDigits(block[0]) && strings.Contains(block[1], "-->") {
		start = 1
	}
	if start >= len(block) {
		return "", false
	}
	head := block[start]
	m := timelineRe.FindStringSubmatch(head)
	if m == nil {
		if head == vttHeader || strings.HasPrefix(head, vttHeader+" ") {
			return "", false
		}
		return strings.Join(block[start:], "\n"), true
	}
	var b strings.Builder
	b.WriteString(fixTime(m[1]))
	b.WriteString(" --> ")
	b.WriteString(fixTime(m[2]))
	b.WriteString(m[3])
	for _, line := range block[start+1:] {
		b.WriteString("\n")
		b.WriteString(line)
	}
	return b.String(), true
}

// fixTime 归一化时间轴：逗号转点、补足 2/3 位（Java fixTime:1139-1154）。
func fixTime(time string) string {
	if m := timeFullRe.FindStringSubmatch(time); m != nil {
		return padLeft(m[1], 2) + ":" + padLeft(m[2], 2) + ":" + padLeft(m[3], 2) + "." + millis(m[4])
	}
	if m := timeShortRe.FindStringSubmatch(time); m != nil {
		return "00:" + padLeft(m[1], 2) + ":" + padLeft(m[2], 2) + "." + millis(m[3])
	}
	return time
}

func millis(value string) string {
	return (value + "000")[:3]
}

func padLeft(value string, width int) string {
	if len(value) >= width {
		return value
	}
	return strings.Repeat("0", width-len(value)) + value
}

// isDigits 对应 Java Character.isDigit 在 ASCII 范围内的行为。
func isDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
