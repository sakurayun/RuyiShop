package video

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// 用本机真实的 ffmpeg / ffprobe 跑受限参数（-protocol_whitelist pipe、强制解复用器、最小环境）：
// 时长探测、抽帧、签名、音频解码都要能用。mp4 用默认封装（moov 在文件末尾，需要回头读）。
// 本机没有 ffmpeg / ffprobe 时跳过。
func TestRealFFmpegPipeline(t *testing.T) {
	for _, bin := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not installed", bin)
		}
	}
	dir := t.TempDir()
	_, fpErr := exec.LookPath("fpcalc")
	prints := map[string]string{} // 同一段音频在各容器里的指纹（有 fpcalc 时）
	cases := []struct {
		name  string
		file  string
		codec []string
	}{
		{"mp4", "in.mp4", []string{"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac"}},
		{"mov", "in.mov", []string{"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac"}},
		{"mkv", "in.mkv", []string{"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac"}},
		{"webm", "in.webm", []string{"-c:v", "libvpx-vp9", "-c:a", "libopus"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(dir, tc.file)
			args := []string{"-hide_banner", "-loglevel", "error", "-y",
				"-f", "lavfi", "-i", "testsrc=duration=3:size=160x120:rate=10",
				"-f", "lavfi", "-i", "sine=frequency=440:duration=3"}
			args = append(append(args, tc.codec...), "-shortest", out)
			if b, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
				t.Skipf("encoder unavailable: %v %s", err, b)
			}
			raw, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			format, err := DetectContainer(raw)
			if err != nil {
				t.Fatalf("detect: %v", err)
			}
			if d := probeDuration(raw, format); d < 2 {
				t.Fatalf("probe duration = %v", d)
			}
			img, err := extractFrame(raw, format, 1)
			if err != nil {
				t.Fatalf("extract frame: %v", err)
			}
			if b := img.Bounds(); b.Dx() != 160 || b.Dy() != 120 {
				t.Fatalf("frame size = %v", b)
			}
			if sig, err := Signature(raw, 3); err != nil || sig == "" {
				t.Fatalf("signature = %q %v", sig, err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := newCommand(ctx, "ffmpeg", audioDecodeArgs(format)...)
			cmd.Stdin = bytes.NewReader(raw)
			var pcm, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &pcm, &stderr
			if err := cmd.Run(); err != nil || pcm.Len() == 0 {
				t.Fatalf("audio decode: %v (%d bytes) %s", err, pcm.Len(), stderr.String())
			}
			if fpErr == nil {
				fp, err := AudioFingerprint(raw)
				if err != nil || fp == "" {
					t.Fatalf("audio fingerprint = %q %v", fp, err)
				}
				prints[tc.name] = fp
			}
		})
	}
	// 编码不同（aac / opus）但音频相同：指纹应高度相似。
	t.Logf("audio fingerprints checked: %d", len(prints))
	for name, fp := range prints {
		if sim := AudioSimilarity(prints["mp4"], fp); sim < 0.85 {
			t.Fatalf("fingerprint similarity mp4 vs %s = %.2f", name, sim)
		}
	}
}
