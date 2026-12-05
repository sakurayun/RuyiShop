package video

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// NV-45：不可信字节交给外部工具前先按文件头判定容器，只认 mp4/mov 与 webm/mkv。
func TestDetectContainer(t *testing.T) {
	mp4 := append([]byte{0, 0, 0, 0x20}, []byte("ftypisom\x00\x00\x02\x00")...)
	mov := append([]byte{0, 0, 0, 0x08}, []byte("wide")...)
	mkv := []byte{0x1A, 0x45, 0xDF, 0xA3, 0x9F, 0x42, 0x86, 0x81}
	for name, tc := range map[string]struct {
		raw  []byte
		want string
	}{
		"mp4": {mp4, formatMOV},
		"mov": {mov, formatMOV},
		"mkv": {mkv, formatMatroska},
	} {
		got, err := DetectContainer(tc.raw)
		if err != nil || got != tc.want {
			t.Errorf("%s: DetectContainer = %q, %v; want %q", name, got, err, tc.want)
		}
	}
	reject := map[string][]byte{
		"hls playlist":    []byte("#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:0\n#EXTINF:10.0,\nfile:///etc/passwd\n"),
		"ffconcat":        []byte("ffconcat version 1.0\nfile 'http://127.0.0.1/x'\n"),
		"html":            []byte("<!doctype html><script>x</script>"),
		"avi riff":        []byte("RIFF\x00\x00\x00\x00AVI LIST"),
		"mpeg-ts":         append([]byte{0x47, 0x40, 0x00, 0x10}, make([]byte, 184)...),
		"empty":           nil,
		"short iso":       []byte{0, 0, 0, 8, 'f', 't'},
		"unknown iso box": append([]byte{0, 0, 0, 8}, []byte("xxxx")...),
	}
	for name, raw := range reject {
		if got, err := DetectContainer(raw); !errors.Is(err, ErrUnsupportedContainer) {
			t.Errorf("%s: DetectContainer = %q, %v; want ErrUnsupportedContainer", name, got, err)
		}
	}
}

// 拒绝的输入不能启动任何进程。
func TestRejectedInputStartsNoProcess(t *testing.T) {
	var calls []string
	orig := newCommand
	newCommand = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		calls = append(calls, name)
		return orig(ctx, name, args...)
	}
	t.Cleanup(func() { newCommand = orig })

	bad := []byte("#EXTM3U\n#EXTINF:1,\nhttp://169.254.169.254/latest/meta-data/\n")
	if _, err := Signature(bad, 3); !errors.Is(err, ErrUnsupportedContainer) {
		t.Fatalf("Signature err = %v, want ErrUnsupportedContainer", err)
	}
	if _, err := AudioFingerprint(bad); !errors.Is(err, ErrUnsupportedContainer) {
		t.Fatalf("AudioFingerprint err = %v, want ErrUnsupportedContainer", err)
	}
	if len(calls) != 0 {
		t.Fatalf("processes started for rejected input: %v", calls)
	}
}

// 每个 ffmpeg / ffprobe 调用都只允许 pipe 协议，并在 -i 之前强制解复用器。
func TestToolArgvRestrictInput(t *testing.T) {
	for name, args := range map[string][]string{
		"frame": frameArgs(formatMOV, "1.000"),
		"probe": probeArgs(formatMatroska),
		"audio": audioDecodeArgs(formatMOV),
	} {
		wl := slices.Index(args, "-protocol_whitelist")
		if wl < 0 || args[wl+1] != "pipe" {
			t.Errorf("%s: missing -protocol_whitelist pipe: %v", name, args)
		}
		f := slices.Index(args, "-f")
		if f < 0 || (args[f+1] != formatMOV && args[f+1] != formatMatroska) {
			t.Errorf("%s: missing forced input format: %v", name, args)
		}
		in := slices.Index(args, "-i")
		if in < 0 {
			in = slices.Index(args, "pipe:0") // ffprobe 的输入是位置参数
		}
		if in < 0 || wl > in || f > in {
			t.Errorf("%s: input restrictions must precede the input: %v", name, args)
		}
		for _, a := range args {
			if strings.Contains(a, "://") || strings.HasPrefix(a, "file:") {
				t.Errorf("%s: unexpected URL argument %q", name, a)
			}
		}
	}
	fp := fpcalcArgs()
	if i := slices.Index(fp, "-format"); i < 0 || fp[i+1] != "s16le" || fp[len(fp)-1] != "-" {
		t.Errorf("fpcalc must read raw PCM from stdin with a forced format: %v", fp)
	}
}

// 子进程不继承服务端环境（密钥、数据库地址等）。
func TestMinimalEnv(t *testing.T) {
	t.Setenv("JWT_SECRET", "dummy-not-a-secret")
	t.Setenv("DATABASE_URL", "postgres://dummy")
	for _, kv := range minimalEnv() {
		k, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(k) {
		case "LC_ALL", "PATH", "SYSTEMROOT", "TMPDIR", "TEMP", "TMP":
		default:
			t.Errorf("unexpected env var passed to tools: %s", k)
		}
	}
	cmd := newCommand(context.Background(), "ffmpeg", "-version")
	if len(cmd.Env) == 0 || cmd.WaitDelay == 0 {
		t.Fatalf("newCommand must set a minimal env and a wait delay: env=%v delay=%v", cmd.Env, cmd.WaitDelay)
	}
}
