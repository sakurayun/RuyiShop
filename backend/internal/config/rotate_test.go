package config

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func randHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// writeTemplateConfig 把仓库里的发布模板原样写成 dir/config.yaml（jwt.secret 是 TemplateJWTSecretPlaceholder）。
func writeTemplateConfig(t *testing.T, dir string) (string, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(backendRoot(t), "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(TemplateJWTSecretPlaceholder)) {
		t.Fatal("config.example.yaml no longer carries the template placeholder")
	}
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, raw
}

func globCount(t *testing.T, pattern string) int {
	t.Helper()
	m, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatal(err)
	}
	return len(m)
}

// NV-03 追加：占位值来自环境变量 JWT_SECRET 时无法自动轮换，拒绝启动，并说明要改什么、改了之后加密设置要重填。
func TestLoadForStartupRefusesPlaceholderFromEnv(t *testing.T) {
	for _, placeholder := range []string{TemplateJWTSecretPlaceholder, DevJWTSecretPlaceholder} {
		clearPlatformEnv(t)
		dir := t.TempDir()
		path, raw := writeTemplateConfig(t, dir)
		t.Setenv("JWT_SECRET", placeholder)

		cfg, rot, err := LoadForStartup(path)
		if err == nil || cfg != nil || rot != nil {
			t.Fatalf("expected refusal, got cfg=%v rot=%v err=%v", cfg != nil, rot != nil, err)
		}
		msg := err.Error()
		for _, want := range []string{"JWT_SECRET", "public placeholder", "至少 32 位", "重新填写"} {
			if !strings.Contains(msg, want) {
				t.Errorf("refusal message missing %q", want)
			}
		}
		if strings.Contains(msg, placeholder) {
			t.Error("refusal message must not echo the secret value")
		}
		if got, _ := os.ReadFile(path); !bytes.Equal(got, raw) {
			t.Error("config.yaml must stay untouched")
		}
		if n := globCount(t, path+".*"); n != 0 {
			t.Errorf("no backup / sidecar expected, found %d", n)
		}
	}

	// 纯环境变量启动（没有配置文件）同样拒绝。
	clearPlatformEnv(t)
	t.Setenv("JWT_SECRET", TemplateJWTSecretPlaceholder)
	if _, _, err := LoadForStartup(""); err == nil || !strings.Contains(err.Error(), "JWT_SECRET") {
		t.Fatalf("env-only placeholder must be refused, got %v", err)
	}
}

// 配置文件不可写时拒绝启动，并给出手动更换的提示。
func TestLoadForStartupRefusesUnwritableConfig(t *testing.T) {
	clearPlatformEnv(t)
	dir := t.TempDir()
	path, raw := writeTemplateConfig(t, dir)
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
		f.Close()
		t.Skip("read-only file is still writable here (running as root?)")
	}

	_, rot, err := LoadForStartup(path)
	if err == nil || rot != nil {
		t.Fatalf("expected refusal for read-only config, got rot=%v err=%v", rot != nil, err)
	}
	for _, want := range []string{"not writable", "可写", "openssl rand -hex 48", "重新填写"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal message missing %q", want)
		}
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, raw) {
		t.Error("config.yaml must stay untouched")
	}
}

// dev 模式照旧放行占位值，不轮换（不能把被跟踪的 config.dev.yaml 改成真实密钥）。
func TestLoadForStartupDoesNotRotateInDev(t *testing.T) {
	clearPlatformEnv(t)
	path := filepath.Join(t.TempDir(), "config.dev.yaml")
	body := "app:\n  env: dev\njwt:\n  secret: \"" + DevJWTSecretPlaceholder + "\"\n  access_ttl_min: 15\n  refresh_ttl_hour: 168\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, rot, err := LoadForStartup(path)
	if err != nil || rot != nil || cfg.JWT.Secret != DevJWTSecretPlaceholder {
		t.Fatalf("dev must load unchanged: rot=%v err=%v", rot != nil, err)
	}
}

// 改写只动 jwt.secret 的值：真实模板（含中文注释、CRLF）替换后与「把占位值原地换成新值」逐字节一致。
func TestReplaceJWTSecretPreservesRestOfFile(t *testing.T) {
	_, raw := writeTemplateConfig(t, t.TempDir())
	secret := randHex(t, rotatedSecretBytes)
	out, current, err := replaceJWTSecret(raw, secret)
	if err != nil {
		t.Fatal(err)
	}
	if current != TemplateJWTSecretPlaceholder {
		t.Fatal("replaceJWTSecret must report the value it replaced")
	}
	want := bytes.Replace(raw, []byte(TemplateJWTSecretPlaceholder), []byte(secret), 1)
	if !bytes.Equal(out, want) {
		t.Fatal("rewrite changed bytes other than the jwt.secret value")
	}

	// 换行符原样保留：LF 与 CRLF 两种写法都只换掉值本身（不依赖仓库里模板文件当前的换行符）。
	lf := "# 注释\napp:\n  env: prod\njwt:\n  secret: \"" + TemplateJWTSecretPlaceholder + "\"   # 注释\n  access_ttl_min: 15\n"
	for name, body := range map[string]string{"lf": lf, "crlf": strings.ReplaceAll(lf, "\n", "\r\n")} {
		out, _, err := replaceJWTSecret([]byte(body), secret)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if string(out) != strings.Replace(body, TemplateJWTSecretPlaceholder, secret, 1) {
			t.Errorf("%s: line endings or surrounding bytes changed", name)
		}
	}

	cases := map[string]string{
		"single-quoted": "jwt:\n  secret: '" + TemplateJWTSecretPlaceholder + "'  # 注释\n  access_ttl_min: 15\n",
		"plain":         "app:\n  env: prod\njwt:\n  access_ttl_min: 15\n  secret: " + DevJWTSecretPlaceholder + "   # 注释\n",
		"flow":          "jwt: {secret: \"" + TemplateJWTSecretPlaceholder + "\", access_ttl_min: 15}\n",
		"upper-key":     "JWT:\n  Secret: \"" + TemplateJWTSecretPlaceholder + "\"\n",
	}
	for name, body := range cases {
		out, _, err := replaceJWTSecret([]byte(body), secret)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !strings.Contains(string(out), "\""+secret+"\"") || strings.Contains(string(out), "REPLACE_WITH") ||
			strings.Contains(string(out), "change-me") {
			t.Errorf("%s: secret not replaced in place", name)
		}
		if strings.Contains(body, "# 注释") && !strings.Contains(string(out), "# 注释") {
			t.Errorf("%s: trailing comment lost", name)
		}
	}

	// 改写不了的写法报错（调用方据此拒绝启动、不做任何改动）。
	for name, body := range map[string]string{
		"block":   "jwt:\n  secret: |\n    " + TemplateJWTSecretPlaceholder + "\n",
		"missing": "app:\n  env: prod\n",
		"anchor":  "jwt:\n  secret: &s \"" + TemplateJWTSecretPlaceholder + "\"\nother: *s\n",
	} {
		if _, _, err := replaceJWTSecret([]byte(body), secret); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

// 数据库事务失败：配置文件不动、旁路文件保留；下次启动复用同一个新密钥（事务已回滚，照常从旧 key 迁移）。
func TestRotateDBFailureLeavesConfigAndReusesSecret(t *testing.T) {
	clearPlatformEnv(t)
	dir := t.TempDir()
	path, raw := writeTemplateConfig(t, dir)

	_, rot, err := LoadForStartup(path)
	if err != nil || rot == nil {
		t.Fatalf("expected rotation plan, got rot=%v err=%v", rot != nil, err)
	}
	var firstNew []byte
	_, err = rot.Rotate(func(oldKey, newKey []byte) error {
		firstNew = append([]byte(nil), newKey...)
		// 顺序保证：数据库提交之前，新密钥已经落盘到旁路文件。
		pending, err := os.ReadFile(rotationSidecarPath(path))
		if err != nil {
			t.Errorf("sidecar must be written before the reseal transaction: %v", err)
		} else if !bytes.Equal(settingsSecretFor(strings.TrimSpace(string(pending))), newKey) {
			t.Error("sidecar must hold the secret the new key derives from")
		}
		if got, _ := os.ReadFile(path); !bytes.Equal(got, raw) {
			t.Error("config.yaml must not change before the transaction commits")
		}
		return errors.New("simulated transaction failure")
	})
	if err == nil || !strings.Contains(err.Error(), "未改动") {
		t.Fatalf("expected refusal after reseal failure, got %v", err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, raw) {
		t.Fatal("config.yaml must stay untouched when the transaction fails")
	}
	if _, err := os.Stat(rotationSidecarPath(path)); err != nil {
		t.Fatalf("sidecar must survive a failed transaction: %v", err)
	}

	cfg, rot, err := LoadForStartup(path)
	if err != nil || rot == nil {
		t.Fatalf("second start must retry rotation, got rot=%v err=%v", rot != nil, err)
	}
	var oldSeen, secondNew []byte
	res, err := rot.Rotate(func(oldKey, newKey []byte) error {
		oldSeen, secondNew = oldKey, newKey
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Resumed || !bytes.Equal(firstNew, secondNew) {
		t.Fatal("retry must reuse the pending secret from the sidecar")
	}
	if !bytes.Equal(oldSeen, settingsSecretFor(TemplateJWTSecretPlaceholder)) {
		t.Fatal("old key must derive from the placeholder")
	}
	if !bytes.Equal(secondNew, settingsSecretFor(cfg.JWT.Secret)) || isWeakSecret(cfg.JWT.Secret) || len(cfg.JWT.Secret) != 2*rotatedSecretBytes {
		t.Fatal("cfg must carry the new strong secret")
	}
	if _, err := os.Stat(rotationSidecarPath(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("sidecar must be removed after success: %v", err)
	}
	reloaded, err := Load(path)
	if err != nil || reloaded.JWT.Secret != cfg.JWT.Secret {
		t.Fatalf("rewritten config must pass prod validation with the new secret: %v", err)
	}
	// 两次尝试的原文件相同，只留一份备份（服务管理器反复重启时不会堆积备份）。
	backups, _ := filepath.Glob(path + rotationBackupInfix + "*")
	if len(backups) != 1 {
		t.Fatalf("identical originals must share one backup, found %d", len(backups))
	}
	if b, _ := os.ReadFile(backups[0]); !bytes.Equal(b, raw) {
		t.Fatal("backup must hold the original config")
	}
}

// 加载配置之后、轮换之前文件里的 jwt.secret 被改了（例如同时启动的另一个进程刚完成轮换）：
// 不能拿旧内容继续，否则会把对方的新密钥覆盖掉。拒绝启动，什么都不改，也不碰数据库。
func TestRotateRefusesWhenConfigChangedAfterLoad(t *testing.T) {
	clearPlatformEnv(t)
	dir := t.TempDir()
	path, raw := writeTemplateConfig(t, dir)
	_, rot, err := LoadForStartup(path)
	if err != nil || rot == nil {
		t.Fatalf("expected rotation plan, got rot=%v err=%v", rot != nil, err)
	}
	other := randHex(t, rotatedSecretBytes)
	changed := bytes.Replace(raw, []byte(TemplateJWTSecretPlaceholder), []byte(other), 1)
	if err := os.WriteFile(path, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	called := false
	_, err = rot.Rotate(func(_, _ []byte) error { called = true; return nil })
	if err == nil || !strings.Contains(err.Error(), "被改动") {
		t.Fatalf("expected refusal for a config changed after load, got %v", err)
	}
	if strings.Contains(err.Error(), other) {
		t.Error("refusal message must not echo the secret value")
	}
	if called {
		t.Fatal("database must not be touched")
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, changed) {
		t.Fatal("the other process's config must stay as it is")
	}
	if n := globCount(t, path+".*"); n != 0 {
		t.Fatalf("no backup / sidecar expected, found %d", n)
	}
}

// 写回配置用的「临时文件 + rename」在这里做不到（单文件挂载、文件被占用）时，必须在动数据库之前发现：
// 拒绝启动，不写旁路文件、不调用重新加密，配置内容不变；问题解决后照常轮换。
func TestRotateRehearsesConfigRewriteBeforeReseal(t *testing.T) {
	clearPlatformEnv(t)
	dir := t.TempDir()
	path, raw := writeTemplateConfig(t, dir)
	_, rot, err := LoadForStartup(path)
	if err != nil || rot == nil {
		t.Fatalf("expected rotation plan, got rot=%v err=%v", rot != nil, err)
	}
	target := rot.File
	renameFile = func(from, to string) error {
		if to == target {
			return errors.New("simulated: device or resource busy")
		}
		return os.Rename(from, to)
	}
	t.Cleanup(func() { renameFile = os.Rename })

	called := false
	_, err = rot.Rotate(func(_, _ []byte) error { called = true; return nil })
	if err == nil || !strings.Contains(err.Error(), "重命名") || !strings.Contains(err.Error(), "数据库也未改动") {
		t.Fatalf("expected refusal before the reseal, got %v", err)
	}
	if called {
		t.Fatal("reseal must not run when the config cannot be rewritten")
	}
	if _, err := os.Stat(rotationSidecarPath(target)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("no sidecar may be written before the rewrite is known to work")
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, raw) {
		t.Fatal("config.yaml must keep its content")
	}
	if tmp, _ := filepath.Glob(filepath.Join(dir, ".config.yaml.tmp-*")); len(tmp) != 0 {
		t.Fatal("failed rehearsal must not leave temp files behind")
	}

	renameFile = os.Rename
	_, rot, err = LoadForStartup(path)
	if err != nil || rot == nil {
		t.Fatalf("expected rotation plan, got rot=%v err=%v", rot != nil, err)
	}
	if _, err := rot.Rotate(func(_, _ []byte) error { called = true; return nil }); err != nil || !called {
		t.Fatalf("rotation must succeed once the rewrite works: %v", err)
	}
	if _, err := Load(path); err != nil {
		t.Fatalf("rotated config must pass prod validation: %v", err)
	}
}

// APP_ENV=prod 指向被跟踪的 config.dev.yaml 时不改写它（真实密钥不能进仓库），拒绝启动并说明怎么做。
func TestLoadForStartupRefusesToRewriteTrackedDevConfig(t *testing.T) {
	clearPlatformEnv(t)
	path := filepath.Join(t.TempDir(), "config.dev.yaml")
	body := "app:\n  env: dev\njwt:\n  secret: \"" + DevJWTSecretPlaceholder + "\"\n  access_ttl_min: 15\n  refresh_ttl_hour: 168\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APP_ENV", "prod")
	_, rot, err := LoadForStartup(path)
	if err == nil || rot != nil {
		t.Fatalf("expected refusal, got rot=%v err=%v", rot != nil, err)
	}
	for _, want := range []string{"config.dev.yaml", "JWT_SECRET", LocalOverlayName} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal message missing %q", want)
		}
	}
	if strings.Contains(err.Error(), DevJWTSecretPlaceholder) {
		t.Error("refusal message must not echo the secret value")
	}
	if got, _ := os.ReadFile(path); string(got) != body {
		t.Fatal("config.dev.yaml must stay untouched")
	}
}

// 配置文件是符号链接：改写链接指向的真实文件，链接本身保留。
func TestRotationFollowsSymlinkedConfig(t *testing.T) {
	clearPlatformEnv(t)
	dir := t.TempDir()
	realDir := filepath.Join(dir, "etc")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	realPath, raw := writeTemplateConfig(t, realDir)
	link := filepath.Join(dir, "config.yaml")
	if err := os.Symlink(realPath, link); err != nil {
		t.Skipf("symlinks unavailable here: %v", err)
	}
	_, rot, err := LoadForStartup(link)
	if err != nil || rot == nil {
		t.Fatalf("expected rotation plan, got rot=%v err=%v", rot != nil, err)
	}
	if _, err := rot.Rotate(func(_, _ []byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the symlink must be kept, not replaced by a regular file")
	}
	got, err := os.ReadFile(realPath)
	if err != nil || bytes.Equal(got, raw) || bytes.Contains(got, []byte(TemplateJWTSecretPlaceholder)) {
		t.Fatal("the link target must carry the new secret")
	}
	if n := globCount(t, realPath+rotationBackupInfix+"*"); n != 1 {
		t.Fatalf("backup must sit next to the real file, found %d", n)
	}
	if _, err := Load(link); err != nil {
		t.Fatalf("rotated config must pass prod validation through the link: %v", err)
	}
}

// 占位值写在 config.local.yaml（叠加覆盖主配置）时，改写的是它，主配置不动。
func TestRotationTargetsLocalOverlay(t *testing.T) {
	clearPlatformEnv(t)
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "config.yaml")
	mainBody := "app:\n  env: prod\njwt:\n  secret: \"\"\n  access_ttl_min: 15\n  refresh_ttl_hour: 168\n"
	if err := os.WriteFile(mainPath, []byte(mainBody), 0o600); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(dir, LocalOverlayName)
	if err := os.WriteFile(local, []byte("jwt:\n  secret: \""+TemplateJWTSecretPlaceholder+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, rot, err := LoadForStartup(mainPath)
	if err != nil || rot == nil {
		t.Fatalf("expected rotation plan, got rot=%v err=%v", rot != nil, err)
	}
	want, _ := filepath.Abs(local)
	if real, err := filepath.EvalSymlinks(want); err == nil {
		want = real // 临时目录本身可能在符号链接下（如 macOS 的 /var）
	}
	if rot.File != want {
		t.Fatalf("rotation must target the overlay, got %s", rot.File)
	}
	if _, err := rot.Rotate(func(_, _ []byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(mainPath); string(got) != mainBody {
		t.Fatal("main config must stay untouched")
	}
	if _, err := Load(mainPath); err != nil {
		t.Fatalf("overlay rotation must make prod validation pass: %v", err)
	}
}

// 写回配置之后、删除旁路文件之前中断：下次启动已不需要轮换，残留的旁路文件被清理；内容不同的不删。
func TestLoadForStartupCleansStaleSidecar(t *testing.T) {
	clearPlatformEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	secret := randHex(t, rotatedSecretBytes)
	body := "app:\n  env: prod\njwt:\n  secret: \"" + secret + "\"\n  access_ttl_min: 15\n  refresh_ttl_hour: 168\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	sidecar := rotationSidecarPath(path)
	if err := os.WriteFile(sidecar, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, rot, err := LoadForStartup(path); err != nil || rot != nil {
		t.Fatalf("strong secret must load without rotation: rot=%v err=%v", rot != nil, err)
	}
	if _, err := os.Stat(sidecar); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale sidecar matching the live secret must be removed")
	}

	if err := os.WriteFile(sidecar, []byte(randHex(t, rotatedSecretBytes)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadForStartup(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sidecar); err != nil {
		t.Fatal("a sidecar holding a different secret must be kept for the operator")
	}
}

// 备份、旁路文件是 0600；改写后的配置沿用原权限但去掉其他用户位（最多 0640，例如 service.sh 设的 0640 保留）。
// Windows 没有 Unix 权限位，跳过。
func TestRotationFilesArePrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix permission bits only")
	}
	for _, tc := range []struct{ orig, wantConfig os.FileMode }{
		{0o644, 0o640},
		{0o640, 0o640},
		{0o600, 0o600},
	} {
		t.Run(tc.orig.String(), func(t *testing.T) {
			clearPlatformEnv(t)
			dir := t.TempDir()
			path, _ := writeTemplateConfig(t, dir)
			if err := os.Chmod(path, tc.orig); err != nil {
				t.Fatal(err)
			}
			_, rot, err := LoadForStartup(path)
			if err != nil || rot == nil {
				t.Fatalf("expected rotation plan: %v", err)
			}
			var sidecarMode os.FileMode
			res, err := rot.Rotate(func(_, _ []byte) error {
				st, err := os.Stat(rotationSidecarPath(path))
				if err != nil {
					return err
				}
				sidecarMode = st.Mode().Perm()
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			for name, c := range map[string]struct {
				p    string
				want os.FileMode
			}{"config": {path, tc.wantConfig}, "backup": {res.BackupPath, 0o600}} {
				st, err := os.Stat(c.p)
				if err != nil {
					t.Fatal(err)
				}
				if st.Mode().Perm() != c.want {
					t.Errorf("%s mode = %o, want %o", name, st.Mode().Perm(), c.want)
				}
			}
			if sidecarMode != 0o600 {
				t.Errorf("sidecar mode = %o, want 600", sidecarMode)
			}
		})
	}
}
