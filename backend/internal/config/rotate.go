package config

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"
)

// 公开占位 jwt.secret 的启动时自动轮换（NV-03 追加）。
//
// 触发条件：非 dev 模式，生效的 jwt.secret 等于已知公开占位值（DevJWTSecretPlaceholder /
// TemplateJWTSecretPlaceholder），并且来自配置文件（config.yaml，或叠加在它上面、写了 jwt.secret 的
// config.local.yaml）。来自环境变量 JWT_SECRET，或配置文件 / 所在目录不可写时，LoadForStartup 直接拒绝启动。
// dev 模式不轮换（照旧放行弱密钥），以免把被跟踪的 config.dev.yaml 改成真实密钥。
//
// 轮换步骤（SecretRotation.Rotate；database.RotatePlaceholderJWTSecret 先拿到数据库 advisory 锁再调用，
// 同时启动的两个进程不会各自生成一个 N）：
//
//  1. 生成新密钥 N（48 字节 crypto/rand，hex 编码，与首次启动生成器同一种编码），在内存里算出只改了
//     jwt.secret 的新配置内容，并重新解析校验其余配置项与原文件完全一致；文件里的 jwt.secret 必须仍是加载时的
//     占位值（否则说明别的进程刚轮换过或有人改过，拒绝启动，重启即可）。失败时什么都不改，拒绝启动。
//  2. 把原配置文件备份为 <file>.bak-<UTC 时间>（0600）；已有内容相同的备份就复用，不会每次重启都多一份。
//  3. 用原内容演练一次第 6 步的「临时文件 + rename 覆盖」（内容不变）。只挂载了单个文件的容器、被其他程序占用的
//     Windows 文件等在这里就失败，数据库还没动，拒绝启动。
//  4. 把 N 原子写入旁路文件 <file>.jwt-rotation（临时文件 + fsync + rename，0600）。它必须在数据库提交之前落盘：
//     数据库一旦改用 N 派生的 key 加密，N 就不能丢。
//  5. 调用方在一个数据库事务里把所有 secretbox 封装的设置从旧 key 换成 N 的 key（database.ResealSettingSecrets）。
//     事务失败：配置文件不动，拒绝启动；旁路文件保留，下次启动复用同一个 N（事务已回滚，数据仍是旧 key，照常迁移）。
//  6. 新配置内容写临时文件 + fsync，再 rename 覆盖原文件（沿用原文件权限，去掉其他用户位，最多 0640）。失败时拒绝启动（见下面的恢复）。
//  7. 删除旁路文件，cfg 换成 N 并重新校验，继续启动。
//
// 恢复逻辑（任何一步中断后再次启动）：
//   - 第 4 步之前中断：数据库和配置文件内容都没动，下次启动重新开始。
//   - 第 4 步之后、第 6 步完成之前中断（包括事务已提交但 rename 失败）：配置文件里还是占位值，下次启动再次进入轮换。
//     发现旁路文件就复用其中的 N，不重新生成。重新加密时每个字段先用旧 key 解，解不开再用 N 的 key 试——
//     能解开说明上次已经迁移过，原样保留；两个都解不开的跳过并告警。之后照常写回配置文件、删除旁路文件。
//     （rename 一直失败时，运维也可以手动把 jwt.secret 改成旁路文件里的值。）
//   - 第 6 步完成、第 7 步之前中断：配置文件里已是 N，不再是占位值，不会再轮换；LoadForStartup 发现旁路文件里的值
//     与生效密钥相同，删掉这个残留文件。
//   - 旁路文件内容无法识别（原子写入，正常不会出现）：拒绝启动，交给运维判断，不猜测。
//
// 配置文件是符号链接时改写链接指向的真实文件（备份、旁路文件也放在它旁边），不会把链接换成普通文件。
// 被跟踪的开发配置 config.dev.yaml 不改写（APP_ENV=prod 指向它时拒绝启动），以免真实密钥进入仓库。
//
// 多个实例共用一个数据库、却各自带着占位值的配置文件时，各实例会生成不同的 N，后提交的那个解不开前一个迁移过的
// 字段（跳过并告警）。发布包是单机部署，不处理这种情况；多实例请统一用环境变量 JWT_SECRET。

const (
	rotationSidecarSuffix = ".jwt-rotation"
	rotationBackupInfix   = ".bak-"
	rotatedSecretBytes    = 48
	// devConfigName 仓库里被跟踪的开发配置，自动轮换不改写它。
	devConfigName = "config.dev.yaml"
)

// renameFile 写回配置用的 rename（测试里替换成会失败的版本）。
var renameFile = os.Rename

// manualRotateConsequence 手动更换 jwt.secret 的后果说明（拒绝启动时附在错误信息里）。
const manualRotateConsequence = "手动更换后，后台加密保存的设置（短信 / 人机验证 AccessKey Secret、S3 Secret Access Key、" +
	"CloudFront 私钥）无法再解密，需要在后台重新填写；所有登录会话失效"

// SecretRotation 启动时要执行的 jwt.secret 轮换，由 LoadForStartup 给出。
type SecretRotation struct {
	// File 提供占位值的配置文件（绝对路径），轮换后的新密钥写回这里。
	File string

	cfg       *Config
	oldSecret string
}

// RotationResult 轮换结果（不含任何密钥）。
type RotationResult struct {
	BackupPath string // 原配置文件的备份
	Resumed    bool   // 接着上次没有完成的轮换（复用了旁路文件里的新密钥）
}

// ResealFunc 在一个数据库事务里把加密设置从 oldKey 换成 newKey。返回错误表示没有确认提交。
type ResealFunc func(oldKey, newKey []byte) error

func rotationSidecarPath(file string) string { return file + rotationSidecarSuffix }

// LoadForStartup 服务启动时读取配置。与 Load 相同，只是 jwt.secret 是公开占位值、且来自可写的配置文件时
// 不拒绝启动，而是返回轮换计划：调用方连上数据库后执行 SecretRotation.Rotate，成功后 cfg 即换成新密钥并已校验。
// 不需要轮换时返回的 *SecretRotation 为 nil。
func LoadForStartup(path string) (*Config, *SecretRotation, error) {
	cfg, err := load(path)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.IsDev() && isPublicPlaceholder(cfg.JWT.Secret) {
		rot, err := planSecretRotation(cfg, path)
		if err == nil {
			err = cfg.validateTTL()
		}
		if err != nil {
			return nil, nil, fmt.Errorf("validate config: %w", err)
		}
		return cfg, rot, nil
	}
	if err := cfg.Validate(); err != nil {
		return nil, nil, fmt.Errorf("validate config: %w", err)
	}
	if path != "" {
		cleanupRotationSidecar(rotationTarget(path), cfg.JWT.Secret)
	}
	return cfg, nil, nil
}

func planSecretRotation(cfg *Config, path string) (*SecretRotation, error) {
	// viper 的 BindEnv / AutomaticEnv 只在环境变量非空时生效，判断方式与之一致。
	if os.Getenv("JWT_SECRET") != "" || path == "" {
		return nil, errors.New("jwt.secret is a public placeholder (environment variable JWT_SECRET): " +
			"环境变量 JWT_SECRET 是公开的占位值，环境变量无法自动轮换，拒绝启动。" +
			"请把 JWT_SECRET 改成至少 32 位的随机串（例如 openssl rand -hex 48 的输出）后重启。" + manualRotateConsequence)
	}
	file := rotationTarget(path)
	if strings.EqualFold(filepath.Base(file), devConfigName) {
		return nil, fmt.Errorf("jwt.secret is a public placeholder in %s: "+
			"%s 是仓库里被跟踪的开发配置，不会自动写入真实密钥，拒绝启动。"+
			"本地开发请把 app.env 设为 dev；否则请用环境变量 JWT_SECRET 或同目录的 %s 提供至少 32 位的随机串"+
			"（例如 openssl rand -hex 48 的输出）。%s", file, devConfigName, LocalOverlayName, manualRotateConsequence)
	}
	if err := checkWritable(file); err != nil {
		return nil, fmt.Errorf("jwt.secret is a public placeholder and %s is not writable: "+
			"配置文件里的 jwt.secret 是公开的占位值，需要自动换成随机密钥，但该文件或所在目录不可写（%v），拒绝启动。"+
			"请让运行服务的账号能写该文件和所在目录后重启（会自动轮换并迁移后台加密设置）；"+
			"或者手动把 jwt.secret 换成至少 32 位的随机串（例如 openssl rand -hex 48 的输出）。%s",
			file, err, manualRotateConsequence)
	}
	return &SecretRotation{File: file, cfg: cfg, oldSecret: cfg.JWT.Secret}, nil
}

// secretSourceFile 生效的 jwt.secret 来自哪个文件：config.local.yaml 写了 jwt.secret 就是它（叠加时覆盖主配置），
// 否则是主配置。
func secretSourceFile(path string) string {
	if local := localOverlayPath(path); local != "" {
		if _, err := os.Stat(local); err == nil {
			v := viper.New()
			v.SetConfigFile(local)
			v.SetConfigType("yaml")
			if v.ReadInConfig() == nil && v.IsSet("jwt.secret") {
				return local
			}
		}
	}
	return path
}

// rotationTarget 生效 jwt.secret 所在文件的真实路径（绝对路径，解析符号链接）。轮换改写的是它，备份、旁路文件、
// 临时文件都放在它旁边；rename 覆盖真实文件，不会把符号链接换成普通文件。
func rotationTarget(path string) string {
	file := secretSourceFile(path)
	if abs, err := filepath.Abs(file); err == nil {
		file = abs
	}
	if real, err := filepath.EvalSymlinks(file); err == nil {
		file = real
	}
	return file
}

// checkWritable 文件能以写方式打开（不截断、不改内容），所在目录能新建文件（备份、旁路文件、临时文件都放在这里）。
func checkWritable(file string) error {
	f, err := os.OpenFile(file, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_ = f.Close()
	probe, err := os.CreateTemp(filepath.Dir(file), ".pointshop-write-check-*")
	if err != nil {
		return err
	}
	name := probe.Name()
	_ = probe.Close()
	return os.Remove(name)
}

// Rotate 执行轮换，步骤与恢复逻辑见文件头注释。返回错误时调用方必须拒绝启动。
// 错误信息只包含路径和原因，不包含任何密钥。
func (r *SecretRotation) Rotate(reseal ResealFunc) (*RotationResult, error) {
	orig, err := os.ReadFile(r.File)
	if err != nil {
		return nil, fmt.Errorf("读取 %s: %w", r.File, err)
	}
	sidecar := rotationSidecarPath(r.File)
	newSecret, resumed, err := readRotationSidecar(sidecar)
	if err != nil {
		return nil, err
	}
	if !resumed {
		if newSecret, err = randomHex(rotatedSecretBytes); err != nil {
			return nil, fmt.Errorf("生成新的 jwt.secret: %w", err)
		}
	}
	updated, current, err := replaceJWTSecret(orig, newSecret)
	if err != nil {
		return nil, fmt.Errorf("无法自动改写 %s 里的 jwt.secret（%v），未做任何改动，拒绝启动。"+
			"请手动把 jwt.secret 换成至少 32 位的随机串（例如 openssl rand -hex 48 的输出）。%s", r.File, err, manualRotateConsequence)
	}
	if current != r.oldSecret {
		// 加载配置之后文件又被改过：多半是同时启动的另一个进程刚完成轮换。用旧内容继续会把它的新密钥覆盖掉。
		return nil, fmt.Errorf("%s 里的 jwt.secret 在启动过程中被改动了（可能是同时启动的另一个进程刚完成轮换），"+
			"未做任何改动，拒绝启动；重新启动即可", r.File)
	}

	backup, err := writeBackup(r.File, orig)
	if err != nil {
		return nil, fmt.Errorf("备份 %s 失败（未做任何改动），拒绝启动：%w", r.File, err)
	}
	// 演练第 6 步：内容不变，只确认「临时文件 + rename 覆盖」在这里能成功，再去动数据库。
	if err := writeFileAtomic(r.File, orig, configFileMode(r.File)); err != nil {
		msg := fmt.Sprintf("无法用「临时文件 + 重命名」的方式改写 %s（%v；常见原因：容器里单独挂载了这一个文件、"+
			"文件被其他程序占用），配置内容未改动，拒绝启动。", r.File, err)
		if resumed {
			msg += fmt.Sprintf("上次轮换生成的新密钥保存在 %s，后台加密设置可能已经改用它：解决问题后重启即可接着完成；"+
				"也可以手动把 jwt.secret 改成该文件里的值。不要删除该文件", sidecar)
		} else {
			msg += "数据库也未改动。请解决问题后重启（会自动轮换并迁移后台加密设置），" +
				"或者手动把 jwt.secret 换成至少 32 位的随机串（例如 openssl rand -hex 48 的输出）。" + manualRotateConsequence
		}
		return nil, errors.New(msg)
	}
	if !resumed {
		if err := writeFileAtomic(sidecar, []byte(newSecret+"\n"), 0o600); err != nil {
			return nil, fmt.Errorf("写入轮换旁路文件 %s 失败（数据库与配置文件均未改动），拒绝启动：%w", sidecar, err)
		}
	}
	if err := reseal(settingsSecretFor(r.oldSecret), settingsSecretFor(newSecret)); err != nil {
		return nil, fmt.Errorf("迁移后台加密设置失败，%s 未改动，拒绝启动：%w（新密钥暂存在 %s，下次启动会接着轮换，不要删除它）",
			r.File, err, sidecar)
	}
	if err := writeFileAtomic(r.File, updated, configFileMode(r.File)); err != nil {
		return nil, fmt.Errorf("后台加密设置已改用新密钥，但写回 %s 失败，拒绝启动：%w。新密钥保存在 %s，"+
			"解决问题后重启即可自动完成轮换，也可以手动把 jwt.secret 改成该文件里的值；"+
			"不要删除该文件，否则这些设置需要在后台重新填写", r.File, err, sidecar)
	}
	if err := os.Remove(sidecar); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("[config] jwt.secret 轮换已完成，但删除 %s 失败：%v（可以手动删除）", sidecar, err)
	}

	r.cfg.JWT.Secret = newSecret
	if err := r.cfg.Validate(); err != nil {
		return nil, fmt.Errorf("validate config: %w", err)
	}
	return &RotationResult{BackupPath: backup, Resumed: resumed}, nil
}

// readRotationSidecar 读上次没有完成的轮换留下的新密钥；没有旁路文件时 ok=false。
func readRotationSidecar(path string) (secret string, ok bool, err error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("读取轮换旁路文件 %s: %w", path, err)
	}
	s := strings.TrimSpace(string(raw))
	if isWeakSecret(s) {
		return "", false, fmt.Errorf("轮换旁路文件 %s 的内容无法识别，拒绝启动：它应当只包含上次轮换生成的新 jwt.secret。"+
			"请检查该文件；确认后台加密设置没有用它迁移过（或者愿意在后台重新填写）后再删除它并重启", path)
	}
	return s, true, nil
}

// cleanupRotationSidecar 不需要轮换时清理残留的旁路文件（第 5 步完成、第 6 步之前中断）。
func cleanupRotationSidecar(file, current string) {
	sidecar := rotationSidecarPath(file)
	raw, err := os.ReadFile(sidecar)
	if err != nil {
		return
	}
	if strings.TrimSpace(string(raw)) == strings.TrimSpace(current) {
		if err := os.Remove(sidecar); err == nil {
			log.Printf("[config] 已清理上次 jwt.secret 轮换留下的 %s", sidecar)
		}
		return
	}
	log.Printf("[SECURITY] 发现上次未完成的 jwt.secret 轮换文件 %s，但其中的密钥与当前生效的不同："+
		"后台加密设置可能是用它加密的。如果后台提示密钥无法解密，可以把 jwt.secret 改回该文件里的值；否则可以删除它", sidecar)
}

// writeBackup 把 data 写到 <file>.bak-<UTC 时间>（0600，不覆盖已有文件），返回备份路径。
// 已有内容完全相同的备份时直接复用：轮换一直失败、服务管理器每隔几秒重启一次时，不会堆出成千上万份备份。
func writeBackup(file string, data []byte) (string, error) {
	if existing := findBackup(file, data); existing != "" {
		return existing, nil
	}
	base := file + rotationBackupInfix + time.Now().UTC().Format("20060102T150405Z")
	name := base
	for i := 2; ; i++ {
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) && i < 100 {
			name = fmt.Sprintf("%s-%d", base, i)
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(data)
		if err == nil {
			err = f.Sync()
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(name)
			return "", err
		}
		return name, nil
	}
}

// findBackup 返回 file 旁边内容与 data 完全相同的备份（没有则为空串）。
func findBackup(file string, data []byte) string {
	dir, prefix := filepath.Dir(file), filepath.Base(file)+rotationBackupInfix
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if b, err := os.ReadFile(p); err == nil && bytes.Equal(b, data) {
			return p
		}
	}
	return ""
}

// renameReplace rename 覆盖目标。Windows 上杀毒 / 索引程序短暂占用文件时 rename 会失败，稍等重试几次。
func renameReplace(from, to string) error {
	err := renameFile(from, to)
	for i := 0; err != nil && runtime.GOOS == "windows" && i < 5; i++ {
		time.Sleep(200 * time.Millisecond)
		err = renameFile(from, to)
	}
	return err
}

// configFileMode 改写配置文件时沿用原文件权限（如 service.sh 设的 0640，让服务所在组可读），
// 但去掉所有「其他用户」位，最多 0640；读不到原文件时用 0600。
func configFileMode(path string) os.FileMode {
	fi, err := os.Stat(path)
	if err != nil {
		return 0o600
	}
	return fi.Mode().Perm() & 0o640
}

// writeFileAtomic 同目录临时文件（权限 mode）写入 + fsync 后 rename 覆盖 path，再尽量 fsync 目录。
func writeFileAtomic(path string, data []byte, mode os.FileMode) (err error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(name)
		}
	}()
	err = tmp.Chmod(mode) // Windows 上只影响只读位
	if err == nil {
		_, err = tmp.Write(data)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err = renameReplace(name, path); err != nil {
		return err
	}
	if d, derr := os.Open(dir); derr == nil {
		_ = d.Sync() // Windows 上目录不支持 fsync，忽略
		_ = d.Close()
	}
	return nil
}

// replaceJWTSecret 只替换 raw 里 jwt.secret 的标量（换成双引号包裹的 secret），注释、键顺序、缩进、换行符原样保留。
// 替换后重新解析校验：jwt.secret 已是新值，其余配置项与原文件完全一致，否则报错。current 是替换前的值。
func replaceJWTSecret(raw []byte, secret string) (out []byte, current string, err error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, "", fmt.Errorf("解析 YAML: %w", err)
	}
	root := &doc
	if root.Kind == yaml.DocumentNode && len(root.Content) == 1 {
		root = root.Content[0]
	}
	node := mappingValue(mappingValue(root, "jwt"), "secret")
	if node == nil {
		return nil, "", errors.New("找不到可以直接改写的 jwt.secret")
	}
	start, end, err := scalarSpan(raw, node)
	if err != nil {
		return nil, "", err
	}
	out = make([]byte, 0, len(raw)+len(secret))
	out = append(out, raw[:start]...)
	out = append(out, '"')
	out = append(out, secret...)
	out = append(out, '"')
	out = append(out, raw[end:]...)
	if err := verifyOnlySecretChanged(raw, out, secret); err != nil {
		return nil, "", err
	}
	return out, node.Value, nil
}

// mappingValue 取映射里 key 对应的值节点（不区分大小写，与 viper 一致；同名键取最后一个）。
func mappingValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	var out *yaml.Node
	for i := 0; i+1 < len(m.Content); i += 2 {
		if strings.EqualFold(m.Content[i].Value, key) {
			out = m.Content[i+1]
		}
	}
	return out
}

var errNotSimpleScalar = errors.New("jwt.secret 不是写在一行里的普通字符串")

// scalarSpan 单行标量 n 在 raw 里的字节区间 [start, end)（含引号）。块标量、多行、带标签或锚点的值不处理。
func scalarSpan(raw []byte, n *yaml.Node) (int, int, error) {
	if n.Kind != yaml.ScalarNode || n.Anchor != "" || n.Style&(yaml.LiteralStyle|yaml.FoldedStyle|yaml.TaggedStyle|yaml.FlowStyle) != 0 {
		return 0, 0, errNotSimpleScalar
	}
	start, ok := byteOffset(raw, n.Line, n.Column)
	if !ok {
		return 0, 0, errNotSimpleScalar
	}
	line := raw[start:]
	if i := bytes.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	switch {
	case n.Style&yaml.DoubleQuotedStyle != 0:
		if len(line) == 0 || line[0] != '"' {
			return 0, 0, errNotSimpleScalar
		}
		for i := 1; i < len(line); i++ {
			switch line[i] {
			case '\\':
				i++
			case '"':
				return start, start + i + 1, nil
			}
		}
	case n.Style&yaml.SingleQuotedStyle != 0:
		if len(line) == 0 || line[0] != '\'' {
			return 0, 0, errNotSimpleScalar
		}
		for i := 1; i < len(line); i++ {
			if line[i] == '\'' {
				if i+1 < len(line) && line[i+1] == '\'' {
					i++
					continue
				}
				return start, start + i + 1, nil
			}
		}
	default:
		if n.Value != "" && bytes.HasPrefix(line, []byte(n.Value)) {
			return start, start + len(n.Value), nil
		}
	}
	return 0, 0, errNotSimpleScalar
}

// byteOffset yaml.v3 的行列号（都从 1 开始，列按字符计）换算成字节偏移。
func byteOffset(raw []byte, line, col int) (int, bool) {
	off := 0
	if line == 1 && bytes.HasPrefix(raw, []byte("\xef\xbb\xbf")) {
		off = 3 // UTF-8 BOM 不计列
	}
	for l := 1; l < line; l++ {
		i := bytes.IndexByte(raw[off:], '\n')
		if i < 0 {
			return 0, false
		}
		off += i + 1
	}
	for c := 1; c < col; c++ {
		if off >= len(raw) || raw[off] == '\n' {
			return 0, false
		}
		_, size := utf8.DecodeRune(raw[off:])
		off += size
	}
	return off, off <= len(raw)
}

// verifyOnlySecretChanged 用 viper（与 Load 相同的解析器）确认 after 的 jwt.secret 是 secret，其余配置项与 before 一致。
func verifyOnlySecretChanged(before, after []byte, secret string) error {
	parse := func(raw []byte) (map[string]any, string, error) {
		v := viper.New()
		v.SetConfigType("yaml")
		if err := v.ReadConfig(bytes.NewReader(raw)); err != nil {
			return nil, "", err
		}
		all := v.AllSettings()
		if j, ok := all["jwt"].(map[string]any); ok {
			delete(j, "secret")
		}
		return all, v.GetString("jwt.secret"), nil
	}
	a, _, err := parse(before)
	if err != nil {
		return fmt.Errorf("解析原配置: %w", err)
	}
	b, got, err := parse(after)
	if err != nil {
		return fmt.Errorf("改写后无法解析: %w", err)
	}
	if got != secret {
		return errors.New("改写后 jwt.secret 不是新值")
	}
	if !reflect.DeepEqual(a, b) {
		return errors.New("改写后其他配置项发生了变化")
	}
	return nil
}
