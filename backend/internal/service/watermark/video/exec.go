package video

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"time"
)

// 外部工具（ffmpeg / ffprobe / fpcalc）的安全约束。
//
// 输入字节来自店铺员工上传的待鉴定视频、卖家上传的虚拟礼物附件，都不可信：
//   - 先按文件头判定容器，只认 mp4/mov（ISO BMFF）与 webm/mkv（EBML），其余在启动任何进程前拒绝；
//   - ffmpeg / ffprobe 用 -f 强制对应的解复用器（不做内容探测），并用 -protocol_whitelist pipe
//     只允许读 stdin，引用型容器无法再打开文件或网络地址；
//   - fpcalc 不直接解码视频，只接收受限 ffmpeg 解出的 s16le PCM（-format s16le）；
//   - 每次调用都有超时，子进程只拿到最小的环境变量。

// ErrUnsupportedContainer 文件头不是允许的视频容器（mp4/mov、webm/mkv）。
var ErrUnsupportedContainer = errors.New("video: unsupported container (only mp4/mov/webm/mkv)")

const (
	formatMOV      = "mov"      // ffmpeg 的 mov,mp4,m4a,3gp,3g2,mj2 解复用器
	formatMatroska = "matroska" // ffmpeg 的 matroska,webm 解复用器

	frameTimeout = 30 * time.Second
	probeTimeout = 20 * time.Second
	audioTimeout = 90 * time.Second

	// audioSeconds 音频指纹只取前 120 秒（与 fpcalc -length 一致）。
	audioSeconds = "120"
	audioRate    = "44100"
	audioChans   = "2"
)

// isoBoxTypes ISO BMFF / QuickTime 文件开头常见的顶层 box。
var isoBoxTypes = map[string]bool{
	"ftyp": true, "moov": true, "mdat": true, "wide": true, "free": true, "skip": true, "pnot": true,
}

// DetectContainer 按文件头判定容器，返回要强制使用的 ffmpeg 解复用器名；不是允许的容器返回 ErrUnsupportedContainer。
func DetectContainer(raw []byte) (string, error) {
	if len(raw) >= 4 && bytes.Equal(raw[:4], []byte{0x1A, 0x45, 0xDF, 0xA3}) {
		return formatMatroska, nil
	}
	if len(raw) >= 8 && isoBoxTypes[string(raw[4:8])] {
		return formatMOV, nil
	}
	return "", ErrUnsupportedContainer
}

// inputArgs 每个 ffmpeg / ffprobe 输入前的固定限制：只允许 pipe 协议、强制解复用器。
func inputArgs(format string) []string {
	return []string{"-protocol_whitelist", "pipe", "-f", format}
}

func frameArgs(format, at string) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-y"}
	args = append(args, inputArgs(format)...)
	return append(args,
		"-ss", at,
		"-i", "pipe:0",
		"-frames:v", "1",
		"-f", "image2pipe",
		"-vcodec", "png",
		"pipe:1",
	)
}

func probeArgs(format string) []string {
	args := []string{"-hide_banner", "-loglevel", "error"}
	args = append(args, inputArgs(format)...)
	return append(args,
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		"pipe:0",
	)
}

// audioDecodeArgs 受限 ffmpeg 把第一条音轨解成 s16le PCM 写到 stdout，交给 fpcalc。
func audioDecodeArgs(format string) []string {
	args := []string{"-hide_banner", "-loglevel", "error"}
	args = append(args, inputArgs(format)...)
	return append(args,
		"-i", "pipe:0",
		"-map", "0:a:0",
		"-t", audioSeconds,
		"-vn", "-sn", "-dn",
		"-acodec", "pcm_s16le",
		"-ar", audioRate,
		"-ac", audioChans,
		"-f", "s16le",
		"pipe:1",
	)
}

// fpcalcArgs fpcalc 只读 stdin 上的原始 PCM（强制 s16le 格式，不做格式探测）。
func fpcalcArgs() []string {
	return []string{
		"-format", "s16le",
		"-rate", audioRate,
		"-channels", audioChans,
		"-json",
		"-raw",
		"-length", audioSeconds,
		"-",
	}
}

// minimalEnv 子进程环境：只保留找动态库 / 临时目录需要的变量，不继承服务端的密钥等配置。
func minimalEnv() []string {
	env := []string{"LC_ALL=C"}
	for _, k := range []string{"PATH", "SYSTEMROOT", "TMPDIR", "TEMP", "TMP"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// newCommand 建子进程：带超时上下文与最小环境。测试替换它来检查参数、确认拒绝时没有启动进程。
var newCommand = func(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = minimalEnv()
	cmd.WaitDelay = 2 * time.Second
	return cmd
}
