#!/usr/bin/env bash
# =============================================================================
# PointShop service installer & manager — Linux (systemd) / macOS (launchd)
# =============================================================================
# 用法：
#   sudo ./service.sh install                 # 安装并启动
#   sudo ./service.sh uninstall               # 停止 + 删除
#        ./service.sh status                  # 查状态
#   sudo ./service.sh start | stop | restart
#        ./service.sh logs                    # 实时日志
#   sudo ./service.sh update                  # 拉最新 release + 校验 + 重启
#   sudo ./service.sh enable-auto-update [小时]   # 默认 6h
#   sudo ./service.sh disable-auto-update
#
# 设计：
#   - Linux 用 systemd（unit + timer 自动检测）
#   - macOS 用 launchd（plist + StartInterval）
#   - 单文件无外部依赖（curl / tar / sha256sum 都是系统自带）
#   - REPO 由 CI 打包时 sed 替换；本地脚本运行时也可由 $POINTSHOP_REPO 覆盖
# =============================================================================
set -eo pipefail

# --- 通过 CI sed 替换 / 环境变量覆盖 --------------------------------------------
DEFAULT_REPO="@@REPO@@"
REPO="${POINTSHOP_REPO:-$DEFAULT_REPO}"
if [[ "$REPO" == "@@REPO@@" ]]; then
  echo "未设置发布仓库：请用环境变量 POINTSHOP_REPO=owner/repo 指定（CI 打包时会自动写入）" >&2
  exit 1
fi

SERVICE_NAME="${POINTSHOP_SERVICE_NAME:-pointshop}"
INSTALL_USER="${POINTSHOP_USER:-pointshop}"

# 私有仓库 release 必须带 GitHub Personal Access Token
# 持久化在 /etc 下 0600 文件里，避免每次手输；优先级：环境变量 > 持久化文件
TOKEN_FILE="${POINTSHOP_TOKEN_FILE:-/etc/pointshop/github-token}"
GH_TOKEN="${POINTSHOP_GITHUB_TOKEN:-}"
if [[ -z "$GH_TOKEN" && -r "$TOKEN_FILE" ]]; then
  GH_TOKEN="$(cat "$TOKEN_FILE" 2>/dev/null | tr -d '[:space:]')"
fi

# --- OS 检测 --------------------------------------------------------------------
OS=""
case "$(uname -s)" in
  Linux*)  OS=linux ;;
  Darwin*) OS=macos ;;
  *) echo "不支持的系统：$(uname -s)"; exit 1 ;;
esac

ARCH=""
case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) echo "不支持的架构：$(uname -m)"; exit 1 ;;
esac

# --- 安装位置 -------------------------------------------------------------------
# 默认安装目录 = 脚本所在目录（用户解压 tar.gz 后，二进制和脚本就在同一目录）。
# 用 readlink -f / realpath 解析符号链接，得到真实路径，避免 /tmp/xxx 这种临时位置。
SCRIPT_PATH="$(cd "$(dirname "$0")" && pwd -P)/$(basename "$0")"
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd -P)"
INSTALL_DIR="${POINTSHOP_DIR:-$SCRIPT_DIR}"

if [[ "$OS" == "linux" ]]; then
  UNIT_FILE="/etc/systemd/system/${SERVICE_NAME}.service"
  TIMER_UNIT="/etc/systemd/system/${SERVICE_NAME}-update.timer"
  TIMER_SERVICE="/etc/systemd/system/${SERVICE_NAME}-update.service"
else
  PLIST_FILE="/Library/LaunchDaemons/com.${SERVICE_NAME}.daemon.plist"
  UPDATE_PLIST="/Library/LaunchDaemons/com.${SERVICE_NAME}.updater.plist"
fi

BIN_PATH="${INSTALL_DIR}/pointshop"
CONFIG_PATH="${INSTALL_DIR}/config.yaml"
DATA_DIR="${INSTALL_DIR}/data"

# --- 颜色 -----------------------------------------------------------------------
if [[ -t 1 ]] && command -v tput >/dev/null 2>&1; then
  BOLD=$(tput bold); DIM=$(tput dim); RED=$(tput setaf 1); GRN=$(tput setaf 2); YLW=$(tput setaf 3); CYN=$(tput setaf 6); RST=$(tput sgr0)
else
  BOLD=""; DIM=""; RED=""; GRN=""; YLW=""; CYN=""; RST=""
fi
say()  { printf "%s\n" "$1"; }
info() { printf "${CYN}[i]${RST} %s\n" "$1"; }
ok()   { printf "${GRN}[✓]${RST} %s\n" "$1"; }
warn() { printf "${YLW}[!]${RST} %s\n" "$1" >&2; }
die()  { printf "${RED}[x]${RST} %s\n" "$1" >&2; exit 1; }

# 旧发布包把 config.example.yaml 原样装成了 config.yaml，其中 jwt.secret 是公开占位值。
# 新版本在 prod 模式下启动时会自动把它换成随机密钥（备份原文件、迁移后台加密设置）；文件不可写时拒绝启动。
TEMPLATE_JWT_PLACEHOLDER="REPLACE_WITH_A_RANDOM_STRING_AT_LEAST_32_CHARS"
config_has_template_secret() {
  [[ -f "$CONFIG_PATH" ]] && grep -qF -- "$TEMPLATE_JWT_PLACEHOLDER" "$CONFIG_PATH"
}
TEMPLATE_SECRET_HELP="${CONFIG_PATH} 里的 jwt.secret 仍是发布模板的公开占位值。
   ↳ 新版本启动时会自动换成随机密钥并写回该文件（原文件备份为 config.yaml.bak-<时间>），后台加密保存的设置自动迁移；所有人需要重新登录。
   ↳ 需要服务账号能写 ${CONFIG_PATH} 及所在目录，否则拒绝启动。也可以先手动换成自己的随机串（例如 openssl rand -hex 48 的输出），但手动更换后后台加密保存的密钥（短信 AccessKey、存储密钥等）需要重新填写。"

need_root() {
  if [[ $EUID -ne 0 ]]; then
    die "本命令需要 root 权限。请用 sudo 重新运行：sudo $0 $*"
  fi
}
have() { command -v "$1" >/dev/null 2>&1; }

# --- JSON 解析（无 jq 也能跑） --------------------------------------------------
# extract_json_field "key" < file → 返回第一个 "key": "value" 的 value
extract_json_field() {
  local key="$1"
  python3 -c "import json,sys; d=json.load(sys.stdin); print(d.get('${key}',''))" 2>/dev/null \
    || grep -oE "\"${key}\":\\s*\"[^\"]*\"" | head -n1 | sed -E "s/\"${key}\":\\s*\"([^\"]*)\"/\\1/"
}
extract_asset_url() {
  local name="$1"
  python3 - "$name" <<'PY' 2>/dev/null || true
import json, sys
data = json.load(sys.stdin)
target = sys.argv[1]
for a in data.get("assets", []):
    if a.get("name") == target:
        print(a.get("browser_download_url", ""))
        break
PY
}

# =============================================================================
# 安装 / 卸载
# =============================================================================
ensure_user_linux() {
  if ! id -u "$INSTALL_USER" >/dev/null 2>&1; then
    info "创建系统用户：$INSTALL_USER"
    useradd --system --no-create-home --shell /usr/sbin/nologin "$INSTALL_USER"
  fi
}

write_systemd_unit() {
  cat > "$UNIT_FILE" <<EOF
[Unit]
Description=PointShop service
Documentation=https://github.com/${REPO}
After=network-online.target postgresql.service redis.service
Wants=network-online.target

[Service]
Type=simple
User=${INSTALL_USER}
Group=${INSTALL_USER}
WorkingDirectory=${INSTALL_DIR}
ExecStart=${BIN_PATH}
# 自更新依赖 systemd 在新二进制就位后再次拉起：
# - Restart=always 让 clean exit (os.Exit(0)) 也触发 restart
# - 自更新路径不 fork，由父进程退出 → systemd 重启 → 启动新二进制
Restart=always
RestartSec=3s
LimitNOFILE=65536
StandardOutput=journal
StandardError=journal

# 安全加固
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=full
ReadWritePaths=${INSTALL_DIR}

[Install]
WantedBy=multi-user.target
EOF
  ok "systemd unit 已写入：$UNIT_FILE"
}

write_launchd_plist() {
  cat > "$PLIST_FILE" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>com.${SERVICE_NAME}.daemon</string>
  <key>ProgramArguments</key>
  <array>
    <string>${BIN_PATH}</string>
  </array>
  <key>WorkingDirectory</key><string>${INSTALL_DIR}</string>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>${INSTALL_DIR}/data/pointshop.log</string>
  <key>StandardErrorPath</key><string>${INSTALL_DIR}/data/pointshop.err.log</string>
</dict>
</plist>
EOF
  chmod 0644 "$PLIST_FILE"
  ok "launchd plist 已写入：$PLIST_FILE"
}

cmd_install() {
  need_root install
  [[ -f "${SCRIPT_DIR}/pointshop" ]] || die "未在脚本同级目录找到 pointshop 二进制：${SCRIPT_DIR}/pointshop"

  info "安装目录：${INSTALL_DIR}"
  mkdir -p "$INSTALL_DIR" "$DATA_DIR"

  # 仅当 INSTALL_DIR 与脚本目录不同（即用户用 POINTSHOP_DIR 指了别处）时才复制二进制
  if [[ "$(cd "$SCRIPT_DIR" && pwd -P)" != "$(cd "$INSTALL_DIR" && pwd -P)" ]]; then
    cp -f "${SCRIPT_DIR}/pointshop" "$BIN_PATH"
    [[ -f "${SCRIPT_DIR}/config.yaml" && ! -f "$CONFIG_PATH" ]] && cp "${SCRIPT_DIR}/config.yaml" "$CONFIG_PATH"
  fi
  chmod 0755 "$BIN_PATH"

  if [[ -f "$CONFIG_PATH" ]]; then
    chmod 0640 "$CONFIG_PATH" 2>/dev/null || true
    info "请确认已编辑：${CONFIG_PATH}（数据库 / Redis 密码 / JWT secret 等）"
    config_has_template_secret && warn "$TEMPLATE_SECRET_HELP"
  else
    info "首次运行将由二进制自动生成 config.yaml；先 install 后编辑该文件再 restart"
  fi

  if [[ "$OS" == "linux" ]]; then
    ensure_user_linux
    chown -R "$INSTALL_USER:$INSTALL_USER" "$INSTALL_DIR"
    write_systemd_unit
    systemctl daemon-reload
    systemctl enable "$SERVICE_NAME"
    systemctl start "$SERVICE_NAME"
    ok "服务已启用并启动。查看：sudo systemctl status $SERVICE_NAME"
  else
    write_launchd_plist
    chown root:wheel "$PLIST_FILE"
    launchctl load -w "$PLIST_FILE"
    ok "launchd 任务已加载。查看：sudo launchctl print system/com.${SERVICE_NAME}.daemon | head"
  fi
  cmd_status
}

cmd_uninstall() {
  need_root uninstall
  if [[ "$OS" == "linux" ]]; then
    systemctl stop "$SERVICE_NAME" 2>/dev/null || true
    systemctl disable "$SERVICE_NAME" 2>/dev/null || true
    rm -f "$UNIT_FILE" "$TIMER_UNIT" "$TIMER_SERVICE"
    systemctl daemon-reload
  else
    launchctl unload -w "$PLIST_FILE" 2>/dev/null || true
    launchctl unload -w "$UPDATE_PLIST" 2>/dev/null || true
    rm -f "$PLIST_FILE" "$UPDATE_PLIST"
  fi
  ok "服务已停止并移除。安装目录 ${INSTALL_DIR} 保留（含数据/配置）；如需彻底清理：sudo rm -rf ${INSTALL_DIR}"
}

# =============================================================================
# 状态 / 启停 / 日志
# =============================================================================
cmd_status() {
  if [[ "$OS" == "linux" ]]; then
    systemctl status "$SERVICE_NAME" --no-pager 2>&1 || true
  else
    launchctl print system/com.${SERVICE_NAME}.daemon 2>&1 | head -20 || true
  fi
  echo
  if [[ -x "$BIN_PATH" ]]; then
    info "本地二进制版本：$($BIN_PATH --version 2>/dev/null || echo unknown)"
  fi
}

cmd_start()   { need_root start;   if [[ "$OS" == "linux" ]]; then systemctl start   "$SERVICE_NAME"; else launchctl load -w "$PLIST_FILE"; fi; ok "已启动"; }
cmd_stop()    { need_root stop;    if [[ "$OS" == "linux" ]]; then systemctl stop    "$SERVICE_NAME"; else launchctl unload "$PLIST_FILE"; fi; ok "已停止"; }
cmd_restart() { need_root restart; if [[ "$OS" == "linux" ]]; then systemctl restart "$SERVICE_NAME"; else launchctl unload "$PLIST_FILE" 2>/dev/null; launchctl load -w "$PLIST_FILE"; fi; ok "已重启"; }

cmd_logs() {
  if [[ "$OS" == "linux" ]]; then
    journalctl -u "$SERVICE_NAME" -f --no-pager
  else
    tail -n 200 -F "${INSTALL_DIR}/data/pointshop.log" "${INSTALL_DIR}/data/pointshop.err.log" 2>/dev/null
  fi
}

# =============================================================================
# 更新（下载 → 校验 → 替换 → 重启）
# =============================================================================
cmd_update() {
  need_root update
  # 占位密钥还在时照常更新：新版本启动时会自动轮换，这里只提示。
  config_has_template_secret && warn "$TEMPLATE_SECRET_HELP"
  have curl || die "缺少 curl"
  have tar  || die "缺少 tar"
  have sha256sum || have shasum || die "缺少 sha256sum 或 shasum"
  hash_cmd="sha256sum"
  have sha256sum || hash_cmd="shasum -a 256"

  # 私有仓库必须带 Token，否则 API 返回 404
  local auth_header=()
  if [[ -n "$GH_TOKEN" ]]; then
    auth_header=(-H "Authorization: Bearer $GH_TOKEN")
    info "使用 GitHub Token 访问私有仓库"
  fi

  info "查询 GitHub 最新 release：${REPO}"
  local api_url="https://api.github.com/repos/${REPO}/releases/latest"
  local meta
  meta=$(curl -fsSL "${auth_header[@]}" -H "Accept: application/vnd.github+json" "$api_url") || {
    if [[ -z "$GH_TOKEN" ]]; then
      die "无法访问 GitHub API：$api_url
   ↳ 如果 ${REPO} 是私有仓库，请设置 GitHub Token：
       sudo mkdir -p $(dirname "$TOKEN_FILE")
       echo 'ghp_xxx' | sudo tee $TOKEN_FILE >/dev/null
       sudo chmod 0600 $TOKEN_FILE
     或一次性：sudo POINTSHOP_GITHUB_TOKEN=ghp_xxx $0 update"
    fi
    die "无法访问 GitHub API：$api_url（token 可能已过期或权限不足）"
  }

  local latest_tag
  latest_tag=$(printf "%s" "$meta" | python3 -c "import json,sys;print(json.load(sys.stdin).get('tag_name',''))" 2>/dev/null \
    || printf "%s" "$meta" | grep -oE '"tag_name":\s*"[^"]*"' | head -n1 | sed -E 's/.*"([^"]*)"$/\1/')
  [[ -n "$latest_tag" ]] || die "解析不到 tag_name"

  local asset_name="pointshop-${latest_tag}-${OS}-${ARCH}.tar.gz"
  [[ "$OS" == "macos" ]] && asset_name="pointshop-${latest_tag}-darwin-${ARCH}.tar.gz"

  # 有 token 时取 asset.url（API 端点，对私有仓库才能下到）；无 token 用 browser_download_url
  local pick_field="browser_download_url"
  [[ -n "$GH_TOKEN" ]] && pick_field="url"

  local asset_url
  asset_url=$(printf "%s" "$meta" | python3 -c "
import json,sys
field='$pick_field'
d=json.load(sys.stdin)
for a in d.get('assets',[]):
  if a.get('name')=='$asset_name':
    print(a.get(field,''))
    break
" 2>/dev/null)
  [[ -n "$asset_url" ]] || die "release 中没有 ${asset_name}"

  local sums_url
  sums_url=$(printf "%s" "$meta" | python3 -c "
import json,sys
field='$pick_field'
d=json.load(sys.stdin)
for a in d.get('assets',[]):
  if a.get('name')=='SHA256SUMS':
    print(a.get(field,''))
    break
" 2>/dev/null)
  [[ -n "$sums_url" ]] || die "release 中没有 SHA256SUMS"

  local cur=""; [[ -x "$BIN_PATH" ]] && cur=$($BIN_PATH --version 2>/dev/null | awk '{print $2}')
  info "当前版本：${cur:-未知}    最新版本：${latest_tag}"
  if [[ "$cur" == "$latest_tag" ]]; then
    ok "已是最新版本"
    return 0
  fi

  local tmp; tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT

  info "下载 ${asset_name}"
  # 私有仓库必须带 Accept: application/octet-stream + Authorization；
  # GitHub 302 到 S3 时 curl 会自动剥掉 Authorization（避免泄漏），符合预期。
  curl -fL# "${auth_header[@]}" -H "Accept: application/octet-stream" \
    -o "${tmp}/asset.tar.gz" "$asset_url" || die "下载失败"

  info "校验 SHA256"
  local expected actual
  expected=$(curl -fsSL "${auth_header[@]}" -H "Accept: application/octet-stream" "$sums_url" \
    | grep -E "  ${asset_name}\$" | awk '{print $1}')
  [[ -n "$expected" ]] || die "SHA256SUMS 中没有 ${asset_name}"
  actual=$($hash_cmd "${tmp}/asset.tar.gz" | awk '{print $1}')
  [[ "$expected" == "$actual" ]] || die "SHA256 不匹配（expected=$expected actual=$actual）"
  ok "校验通过"

  info "解包"
  mkdir -p "${tmp}/x"
  tar -xzf "${tmp}/asset.tar.gz" -C "${tmp}/x"
  local new_bin; new_bin=$(find "${tmp}/x" -maxdepth 3 -name pointshop -type f | head -n1)
  [[ -n "$new_bin" ]] || die "归档内未找到 pointshop 二进制"
  chmod 0755 "$new_bin"

  info "停服 → 替换 → 重启"
  cmd_stop
  cp -f "$BIN_PATH" "${BIN_PATH}.bak.$(date +%s)" 2>/dev/null || true
  cp -f "$new_bin" "$BIN_PATH"
  chmod 0755 "$BIN_PATH"
  [[ "$OS" == "linux" ]] && chown "$INSTALL_USER:$INSTALL_USER" "$BIN_PATH"

  # 用 systemctl/launchctl 显式 restart 而非 start：
  #   - 幂等：无论旧进程残留与否都保证拉起新的
  #   - 失败时立刻吐日志，不让升级"看起来成功"实际服务挂着
  info "执行 restart"
  if [[ "$OS" == "linux" ]]; then
    systemctl restart "$SERVICE_NAME" || {
      warn "systemctl restart 失败，最近日志："
      journalctl -u "$SERVICE_NAME" -n 30 --no-pager 2>/dev/null || true
      die "升级后服务未能重启。新二进制已就位（${BIN_PATH}），备份在 ${BIN_PATH}.bak.*"
    }
  else
    launchctl unload "$PLIST_FILE" 2>/dev/null || true
    launchctl load -w "$PLIST_FILE" || die "launchctl 重新加载失败"
  fi

  # 健康自检：等 3 秒让 HTTP 监听就绪后核对 active 状态
  sleep 3
  if [[ "$OS" == "linux" ]]; then
    if ! systemctl is-active --quiet "$SERVICE_NAME"; then
      warn "服务未处于 active 状态，最近日志："
      journalctl -u "$SERVICE_NAME" -n 30 --no-pager 2>/dev/null || true
      die "升级后服务未能起来。新版二进制已替换到 $BIN_PATH，备份在 ${BIN_PATH}.bak.*"
    fi
  else
    if ! launchctl print "system/com.${SERVICE_NAME}.daemon" >/dev/null 2>&1; then
      warn "launchd 任务未注册或加载失败，错误日志："
      tail -n 30 "${INSTALL_DIR}/data/pointshop.err.log" 2>/dev/null || true
      die "升级后服务未能起来"
    fi
  fi

  # 取运行中的实际版本印证
  local newver=""
  [[ -x "$BIN_PATH" ]] && newver=$("$BIN_PATH" --version 2>/dev/null | awk '{print $2}')
  ok "已升级到 ${latest_tag}${newver:+（实际运行 ${newver}）}，服务已重启 ✓"
}

# =============================================================================
# 后台自动更新（systemd timer / launchd interval）
# =============================================================================
cmd_enable_auto_update() {
  need_root enable-auto-update
  local hours="${1:-6}"
  if ! [[ "$hours" =~ ^[0-9]+$ ]] || (( hours < 1 || hours > 168 )); then
    die "间隔小时数必须为 1..168 整数"
  fi
  local self_path; self_path="$(cd "$(dirname "$0")" && pwd)/$(basename "$0")"

  if [[ "$OS" == "linux" ]]; then
    cat > "$TIMER_SERVICE" <<EOF
[Unit]
Description=PointShop self-update one-shot
[Service]
Type=oneshot
ExecStart=${self_path} update
EOF
    cat > "$TIMER_UNIT" <<EOF
[Unit]
Description=PointShop self-update timer (every ${hours}h)
[Timer]
OnBootSec=15min
OnUnitActiveSec=${hours}h
Persistent=true
[Install]
WantedBy=timers.target
EOF
    systemctl daemon-reload
    systemctl enable --now "${SERVICE_NAME}-update.timer"
    ok "已启用 systemd timer，每 ${hours} 小时跑一次 update"
    systemctl list-timers "${SERVICE_NAME}-update.timer" --no-pager || true
  else
    local interval=$((hours*3600))
    cat > "$UPDATE_PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>com.${SERVICE_NAME}.updater</string>
  <key>ProgramArguments</key>
  <array><string>${self_path}</string><string>update</string></array>
  <key>StartInterval</key><integer>${interval}</integer>
  <key>RunAtLoad</key><false/>
</dict>
</plist>
EOF
    chmod 0644 "$UPDATE_PLIST"
    launchctl load -w "$UPDATE_PLIST"
    ok "已启用 launchd updater，每 ${interval}s 跑一次 update"
  fi
}

# =============================================================================
# Token 管理（私有仓库必备）
# =============================================================================
cmd_set_token() {
  need_root set-token
  local tok="${1:-}"
  if [[ -z "$tok" ]]; then
    # 交互式：从 stdin 读，不回显
    printf "粘贴 GitHub Personal Access Token（输入不回显，回车确认）: "
    IFS= read -rs tok
    echo
  fi
  tok="$(printf "%s" "$tok" | tr -d '[:space:]')"
  if [[ -z "$tok" ]]; then
    die "token 为空"
  fi
  if [[ "$tok" != ghp_* && "$tok" != github_pat_* ]]; then
    warn "token 前缀不像 GitHub PAT（应为 ghp_ 或 github_pat_）；仍保存，请自行核实。"
  fi

  mkdir -p "$(dirname "$TOKEN_FILE")"
  chmod 0700 "$(dirname "$TOKEN_FILE")" 2>/dev/null || true
  umask 077
  printf "%s\n" "$tok" > "$TOKEN_FILE"
  chmod 0600 "$TOKEN_FILE"

  GH_TOKEN="$tok"
  ok "已保存到 $TOKEN_FILE（权限 0600）"

  # 即时验证一次：拉一下 latest release，告诉用户能不能用
  info "联通性测试：GET /repos/${REPO}/releases/latest"
  local code
  code=$(curl -sS -o /dev/null -w "%{http_code}" \
    -H "Authorization: Bearer $tok" \
    -H "Accept: application/vnd.github+json" \
    "https://api.github.com/repos/${REPO}/releases/latest")
  case "$code" in
    200) ok "Token 验证通过 ✓（可以正常拉取 ${REPO} 的 release）" ;;
    401) die "Token 无效或已过期（HTTP 401）" ;;
    403) die "Token 权限不足（HTTP 403）：fine-grained PAT 需要 Contents: Read" ;;
    404) die "Token 看不到 ${REPO}：fine-grained PAT 要勾上这个仓库的 access" ;;
    *)   warn "联通性测试返回 HTTP $code（不影响保存）" ;;
  esac
}

cmd_clear_token() {
  need_root clear-token
  if [[ -f "$TOKEN_FILE" ]]; then
    rm -f "$TOKEN_FILE"
    ok "已删除 $TOKEN_FILE"
  else
    info "没有持久化 token 可删"
  fi
  GH_TOKEN=""
}

cmd_disable_auto_update() {
  need_root disable-auto-update
  if [[ "$OS" == "linux" ]]; then
    systemctl disable --now "${SERVICE_NAME}-update.timer" 2>/dev/null || true
    rm -f "$TIMER_UNIT" "$TIMER_SERVICE"
    systemctl daemon-reload
  else
    launchctl unload -w "$UPDATE_PLIST" 2>/dev/null || true
    rm -f "$UPDATE_PLIST"
  fi
  ok "已禁用自动更新"
}

# =============================================================================
# 入口
# =============================================================================
usage() {
  cat <<EOF
${BOLD}PointShop service manager${RST}

  ${CYN}install${RST}                   安装并启动服务（首次部署）
  ${CYN}uninstall${RST}                 停止并移除服务
  ${CYN}status${RST}                    查看服务状态 + 版本号
  ${CYN}start | stop | restart${RST}    启停
  ${CYN}logs${RST}                      实时日志
  ${CYN}update${RST}                    手动更新到 GitHub 最新 release
  ${CYN}enable-auto-update [小时]${RST}  开启周期自动更新（默认 6 小时）
  ${CYN}disable-auto-update${RST}       关闭周期自动更新
  ${CYN}set-token [TOKEN]${RST}         保存 GitHub PAT（私有仓库必备），缺省进交互输入
  ${CYN}clear-token${RST}               删除已保存的 token

环境变量：
  POINTSHOP_REPO            GitHub 仓库坐标（默认嵌入 ${REPO}）
  POINTSHOP_DIR             安装目录（默认 ${INSTALL_DIR}）
  POINTSHOP_USER            运行账号（默认 ${INSTALL_USER}，仅 Linux）
  POINTSHOP_GITHUB_TOKEN    临时覆盖持久化 token（一次性使用）
  POINTSHOP_TOKEN_FILE      Token 文件位置（默认 ${TOKEN_FILE}）

平台：$OS/$ARCH    仓库：$REPO    Token：$([[ -n "$GH_TOKEN" ]] && echo "已配置" || echo "未配置")
EOF
}

case "${1:-}" in
  install)              shift; cmd_install "$@" ;;
  uninstall)            shift; cmd_uninstall "$@" ;;
  status)               shift; cmd_status "$@" ;;
  start)                shift; cmd_start "$@" ;;
  stop)                 shift; cmd_stop "$@" ;;
  restart)              shift; cmd_restart "$@" ;;
  logs)                 shift; cmd_logs "$@" ;;
  update)               shift; cmd_update "$@" ;;
  enable-auto-update)   shift; cmd_enable_auto_update "$@" ;;
  disable-auto-update)  shift; cmd_disable_auto_update "$@" ;;
  set-token)            shift; cmd_set_token "$@" ;;
  clear-token)          shift; cmd_clear_token "$@" ;;
  -h|--help|help|"")    usage ;;
  *) usage; exit 2 ;;
esac
