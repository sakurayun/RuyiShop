package video

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/bits"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
)

// 音频 Chromaprint 指纹：与视频 pHash 签名互为冗余。
//
// 视频帧在剧烈剪辑/调色/重编码后 pHash 会失真；但人耳无法区分的小幅音轨修改不会改变
// Chromaprint 的频谱包络指纹，因此**音频指纹对视频转码、空间裁剪、调色完全免疫**。
//
// 实现方式：
//   - 通过 fpcalc 子进程（Chromaprint 官方工具，与 ffmpeg 同生态）。
//   - 音轨由受限的 ffmpeg（强制解复用器 + 只允许 pipe 协议）解成 PCM 再交给 fpcalc，
//     fpcalc 不直接解析不可信的视频文件（见 exec.go）。
//   - 输出 32-bit/段的 fingerprint 数组。
//
// 缺 fpcalc 时整条链路静默禁用。

var (
	fpcalcAvail  int32 // 0 unknown, 1 yes, -1 no
	fpcalcProbed sync.Once
)

// AudioBackendAvailable 检测系统是否安装了 fpcalc（Chromaprint 命令行工具）。
//
// 安装方式：
//   - Linux:   apt install libchromaprint-tools
//   - macOS:   brew install chromaprint
//   - Windows: scoop install chromaprint
func AudioBackendAvailable() bool {
	fpcalcProbed.Do(func() {
		if _, err := exec.LookPath("fpcalc"); err != nil {
			atomic.StoreInt32(&fpcalcAvail, -1)
			return
		}
		atomic.StoreInt32(&fpcalcAvail, 1)
	})
	return atomic.LoadInt32(&fpcalcAvail) == 1
}

// fpcalcOutput fpcalc -json 输出结构。
type fpcalcOutput struct {
	Duration    float64 `json:"duration"`
	Fingerprint []int64 `json:"fingerprint"` // raw 模式下是 int 数组；每元素 32 bit
}

// AudioFingerprint 为视频文件计算音频指纹（int32 数组 → hex 串），失败返回 ("", err)。
//
// 指纹长度与音频时长成正比：每秒约 7-8 个 int32（Chromaprint 默认采样率）。
// 超过 120 秒的会被截到 120 秒，避免特别长的视频拖慢匹配。
func AudioFingerprint(rawVideo []byte) (string, error) {
	if len(rawVideo) == 0 {
		return "", errors.New("audio: empty input")
	}
	// 先看文件头：不是允许的容器就不启动任何进程。
	format, err := DetectContainer(rawVideo)
	if err != nil {
		return "", err
	}
	if !AudioBackendAvailable() {
		return "", errors.New("audio: fpcalc not available")
	}
	// fpcalc 不直接解码视频（它没有协议白名单）：受限 ffmpeg 解出前 120 秒 PCM，经管道交给 fpcalc。
	if !Available() {
		return "", errors.New("audio: ffmpeg not available")
	}
	out, err := runAudioPipeline(rawVideo, format)
	if err != nil {
		return "", err
	}
	var parsed fpcalcOutput
	if err := json.Unmarshal(out, &parsed); err != nil {
		return "", fmt.Errorf("fpcalc: parse json: %w", err)
	}
	if len(parsed.Fingerprint) == 0 {
		return "", errors.New("audio: empty fingerprint (no audio track?)")
	}
	// 编码为定长 8 字符 hex 数组，用 ":" 拼接（与视频签名格式风格一致）
	parts := make([]string, len(parsed.Fingerprint))
	for i, v := range parsed.Fingerprint {
		parts[i] = fmt.Sprintf("%08x", uint32(v))
	}
	return strings.Join(parts, ":"), nil
}

// runAudioPipeline ffmpeg（受限输入，解出 s16le PCM）→ os.Pipe → fpcalc（-format s16le），返回 fpcalc 的 JSON 输出。
// PCM 不经过本进程内存。fpcalc 读够 120 秒后可能提前关管道，ffmpeg 因此报写错误不算失败。
func runAudioPipeline(rawVideo []byte, format string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), audioTimeout)
	defer cancel()
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	ff := newCommand(ctx, "ffmpeg", audioDecodeArgs(format)...)
	ff.Stdin = bytes.NewReader(rawVideo)
	ff.Stdout = pw
	var ffErr bytes.Buffer
	ff.Stderr = &ffErr
	fp := newCommand(ctx, "fpcalc", fpcalcArgs()...)
	fp.Stdin = pr
	var out, fpErr bytes.Buffer
	fp.Stdout = &out
	fp.Stderr = &fpErr
	if err := ff.Start(); err != nil {
		pr.Close()
		pw.Close()
		return nil, fmt.Errorf("ffmpeg: %w", err)
	}
	pw.Close() // 子进程持有写端；父进程关掉，ffmpeg 退出后 fpcalc 才能读到 EOF
	if err := fp.Start(); err != nil {
		pr.Close()
		cancel()
		_ = ff.Wait()
		return nil, fmt.Errorf("fpcalc: %w", err)
	}
	pr.Close()
	fpRunErr := fp.Wait()
	ffRunErr := ff.Wait()
	if fpRunErr != nil {
		if ffRunErr != nil {
			return nil, fmt.Errorf("audio decode: %w (stderr=%s)", ffRunErr, strings.TrimSpace(ffErr.String()))
		}
		return nil, fmt.Errorf("fpcalc: %w (stderr=%s)", fpRunErr, strings.TrimSpace(fpErr.String()))
	}
	return out.Bytes(), nil
}

// AudioSimilarity 比较两条音频指纹的相似度。
//
// Chromaprint 的标准做法：把两条指纹按 int32 序列对齐后逐位比汉明距离，
// 总相似度 = (32 - avg_hamming) / 32。0.0~1.0，> 0.85 视为同源。
//
// 这里实现滑窗对齐：枚举 offset 找最优起点，避开"剪辑/前后裁切"导致的整体偏移。
func AudioSimilarity(a, b string) float64 {
	aArr := parseFingerprint(a)
	bArr := parseFingerprint(b)
	if len(aArr) == 0 || len(bArr) == 0 {
		return 0
	}
	// 让 aArr 是较短的那条；偏移在 bArr 中滑动
	if len(aArr) > len(bArr) {
		aArr, bArr = bArr, aArr
	}
	bestSim := 0.0
	maxOffset := len(bArr) - len(aArr)
	for offset := 0; offset <= maxOffset; offset++ {
		totalHamming := 0
		for i, av := range aArr {
			bv := bArr[offset+i]
			totalHamming += bits.OnesCount32(av ^ bv)
		}
		avgHam := float64(totalHamming) / float64(len(aArr))
		sim := (32.0 - avgHam) / 32.0
		if sim > bestSim {
			bestSim = sim
		}
	}
	return bestSim
}

func parseFingerprint(s string) []uint32 {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ":")
	out := make([]uint32, 0, len(parts))
	for _, p := range parts {
		var v uint32
		if _, err := fmt.Sscanf(strings.TrimSpace(p), "%08x", &v); err == nil {
			out = append(out, v)
		}
	}
	return out
}
