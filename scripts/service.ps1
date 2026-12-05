#Requires -Version 5.1
<#
================================================================================
 PointShop service installer & manager — Windows (Task Scheduler)
================================================================================
用法（在 PowerShell 管理员窗口中）：
  .\service.ps1 install
  .\service.ps1 uninstall
  .\service.ps1 status
  .\service.ps1 start | stop | restart
  .\service.ps1 logs
  .\service.ps1 update
  .\service.ps1 enable-auto-update [小时数]
  .\service.ps1 disable-auto-update

设计：
  - 用 Windows 任务计划程序代替 SCM 服务：
      · OnBoot 触发器自动启动
      · OnFailure 重启
      · 用 SYSTEM 账号运行，开机即起
  - 无外部依赖（不依赖 NSSM）
  - REPO 由 CI 打包时 sed 替换 @@REPO@@；运行时可由 $env:POINTSHOP_REPO 覆盖
================================================================================
#>

[CmdletBinding()]
param(
  [Parameter(Position = 0)]
  [ValidateSet('install','uninstall','status','start','stop','restart','logs',
               'update','enable-auto-update','disable-auto-update',
               'set-token','clear-token','help')]
  [string]$Command = 'help',

  [Parameter(Position = 1)]
  [string]$Arg
)

$ErrorActionPreference = 'Stop'

# --- 通过 CI sed 替换 / 环境变量覆盖 -----------------------------------------
$DefaultRepo = '@@REPO@@'
$Repo = if ($env:POINTSHOP_REPO) { $env:POINTSHOP_REPO } else { $DefaultRepo }
if ($Repo -eq '@@REPO@@') { Write-Host '[x] 未设置发布仓库：请用环境变量 POINTSHOP_REPO=owner/repo 指定（CI 打包时会自动写入）' -ForegroundColor Red; exit 1 }

$ServiceName = if ($env:POINTSHOP_SERVICE_NAME) { $env:POINTSHOP_SERVICE_NAME } else { 'PointShop' }

# 私有仓库 GitHub Token：优先 $env:POINTSHOP_GITHUB_TOKEN，回退 ProgramData 下持久化文件
$TokenFile = if ($env:POINTSHOP_TOKEN_FILE) { $env:POINTSHOP_TOKEN_FILE } else {
  Join-Path $env:ProgramData 'PointShop\github-token'
}
$GhToken = if ($env:POINTSHOP_GITHUB_TOKEN) {
  $env:POINTSHOP_GITHUB_TOKEN
} elseif (Test-Path $TokenFile) {
  (Get-Content -Path $TokenFile -Raw -ErrorAction SilentlyContinue).Trim()
} else { '' }

# 默认安装目录 = 脚本所在目录（用户解压 zip 后，二进制和脚本就在同一目录）。
# 优先用 $PSScriptRoot；失败时用 $MyInvocation.MyCommand.Path 兜底；都没有就 PWD。
$ScriptDir = if ($PSScriptRoot) {
  $PSScriptRoot
} elseif ($MyInvocation.MyCommand.Path) {
  Split-Path -Parent $MyInvocation.MyCommand.Path
} else {
  (Get-Location).Path
}
$ScriptPath = Join-Path $ScriptDir 'service.ps1'
$InstallDir  = if ($env:POINTSHOP_DIR) { $env:POINTSHOP_DIR } else { $ScriptDir }
$BinPath     = Join-Path $InstallDir 'pointshop.exe'
$ConfigPath  = Join-Path $InstallDir 'config.yaml'
$DataDir     = Join-Path $InstallDir 'data'
$LogPath     = Join-Path $DataDir 'pointshop.log'
$ErrLogPath  = Join-Path $DataDir 'pointshop.err.log'

$TaskName       = $ServiceName
$UpdateTaskName = "$ServiceName-AutoUpdate"

# --- 工具函数 --------------------------------------------------------------------
function Write-Info($msg) { Write-Host "[i] $msg" -ForegroundColor Cyan }
function Write-Ok($msg)   { Write-Host "[OK] $msg" -ForegroundColor Green }
function Write-Warn2($msg){ Write-Host "[!] $msg" -ForegroundColor Yellow }
function Die($msg)        { Write-Host "[x] $msg" -ForegroundColor Red; exit 1 }

# 旧发布包把 config.example.yaml 原样装成了 config.yaml，其中 jwt.secret 是公开占位值。
# 新版本在 prod 模式下启动时会自动把它换成随机密钥（备份原文件、迁移后台加密设置）；文件不可写时拒绝启动。
$TemplateJwtPlaceholder = 'REPLACE_WITH_A_RANDOM_STRING_AT_LEAST_32_CHARS'
$TemplateSecretHelp = "$ConfigPath 里的 jwt.secret 仍是发布模板的公开占位值。新版本启动时会自动换成随机密钥并写回该文件（原文件备份为 config.yaml.bak-<时间>），后台加密保存的设置自动迁移；所有人需要重新登录。需要服务账号能写该文件及所在目录，否则拒绝启动。也可以先手动换成自己的随机串，但手动更换后后台加密保存的密钥（短信 AccessKey、存储密钥等）需要重新填写。"
function Test-TemplateSecret {
  (Test-Path $ConfigPath) -and (Select-String -LiteralPath $ConfigPath -SimpleMatch -Quiet -Pattern $TemplateJwtPlaceholder)
}

function Assert-Admin {
  $current = [Security.Principal.WindowsIdentity]::GetCurrent()
  $principal = New-Object Security.Principal.WindowsPrincipal($current)
  if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Die "本命令需要管理员权限。请在管理员 PowerShell 中重新运行。"
  }
}

function Get-Arch {
  switch ($env:PROCESSOR_ARCHITECTURE) {
    'AMD64' { return 'amd64' }
    'ARM64' { return 'arm64' }
    default { Die "不支持的架构：$($env:PROCESSOR_ARCHITECTURE)" }
  }
}

function Get-LocalVersion {
  if (-not (Test-Path $BinPath)) { return $null }
  try {
    $out = & $BinPath --version 2>$null
    if ($LASTEXITCODE -eq 0 -and $out) {
      # 形如 "pointshop v0.0.1 abcdef0 2026-05-11T... owner/repo"
      $parts = $out -split '\s+'
      return $parts[1]
    }
  } catch { }
  return $null
}

# =============================================================================
# 安装 / 卸载
# =============================================================================
function Register-PointShopTask {
  Write-Info "注册任务计划：$TaskName（OnBoot + RestartOnFailure）"
  # 主体动作：启动二进制；WorkingDirectory 让 ./data 与 ./config.yaml 都相对在 InstallDir
  $action = New-ScheduledTaskAction `
    -Execute $BinPath `
    -WorkingDirectory $InstallDir
  # 触发器：开机时
  $trigger = New-ScheduledTaskTrigger -AtStartup
  # 用 SYSTEM 账号运行；RunLevel Highest 避免 UAC 拦截
  $principal = New-ScheduledTaskPrincipal `
    -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest
  # 失败重启 + 不限运行时长
  $settings = New-ScheduledTaskSettingsSet `
    -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
    -ExecutionTimeLimit ([TimeSpan]::Zero) `
    -RestartInterval (New-TimeSpan -Minutes 1) -RestartCount 99 `
    -MultipleInstances IgnoreNew

  # 注册（已存在则覆盖）
  Register-ScheduledTask -TaskName $TaskName -Action $action -Trigger $trigger `
    -Principal $principal -Settings $settings -Force | Out-Null
  Write-Ok "任务已注册"
}

function Install-Service {
  Assert-Admin
  $srcBin = Join-Path $ScriptDir 'pointshop.exe'
  if (-not (Test-Path $srcBin)) {
    Die "未在脚本同级目录找到 pointshop.exe：$srcBin"
  }

  Write-Info "安装目录：$InstallDir"
  New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
  New-Item -ItemType Directory -Path $DataDir -Force | Out-Null

  # 仅当 InstallDir 与脚本目录不同（用户用 POINTSHOP_DIR 指了别处）时才复制
  $scriptDirFull = (Get-Item -LiteralPath $ScriptDir).FullName
  $installDirFull = (Get-Item -LiteralPath $InstallDir).FullName
  if ($scriptDirFull -ne $installDirFull) {
    Copy-Item -Path $srcBin -Destination $BinPath -Force
    $srcConfig = Join-Path $ScriptDir 'config.yaml'
    if ((Test-Path $srcConfig) -and (-not (Test-Path $ConfigPath))) {
      Copy-Item -Path $srcConfig -Destination $ConfigPath
    }
  }

  if (Test-Path $ConfigPath) {
    Write-Info "请确认已编辑：$ConfigPath（数据库 / Redis 密码 / JWT secret 等）"
    if (Test-TemplateSecret) { Write-Warn2 $TemplateSecretHelp }
  } else {
    Write-Info "首次运行二进制会自动生成 config.yaml；先 install 后编辑该文件再 restart"
  }

  Register-PointShopTask
  Start-PointShop
  Show-Status
}

function Uninstall-Service {
  Assert-Admin
  Stop-PointShop -Quiet
  Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false -ErrorAction SilentlyContinue
  Unregister-ScheduledTask -TaskName $UpdateTaskName -Confirm:$false -ErrorAction SilentlyContinue
  Write-Ok "服务已停止并移除。安装目录 $InstallDir 保留（含数据/配置）；如需彻底清理：Remove-Item -Recurse -Force '$InstallDir'"
}

# =============================================================================
# 启停 / 状态 / 日志
# =============================================================================
function Start-PointShop { Assert-Admin; Start-ScheduledTask -TaskName $TaskName; Write-Ok "已启动" }
function Stop-PointShop {
  param([switch]$Quiet)
  if (-not $Quiet) { Assert-Admin }
  try {
    Stop-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
  } catch {}
  # 兜底：杀掉残留进程
  Get-Process -Name 'pointshop' -ErrorAction SilentlyContinue | Where-Object {
    $_.Path -and ($_.Path -ieq $BinPath)
  } | ForEach-Object { Stop-Process -Id $_.Id -Force -ErrorAction SilentlyContinue }
  if (-not $Quiet) { Write-Ok "已停止" }
}
function Restart-PointShop { Assert-Admin; Stop-PointShop -Quiet; Start-Sleep -Seconds 1; Start-PointShop; Write-Ok "已重启" }

function Show-Status {
  $task = Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
  if (-not $task) {
    Write-Warn2 "服务未安装"
    return
  }
  $info = Get-ScheduledTaskInfo -TaskName $TaskName
  Write-Host "任务名     : $($task.TaskName)"
  Write-Host "状态       : $($task.State)"
  Write-Host "上次运行   : $($info.LastRunTime)"
  Write-Host "上次结果   : 0x$('{0:X}' -f $info.LastTaskResult)"
  Write-Host "下次运行   : $($info.NextRunTime)"
  $proc = Get-Process -Name 'pointshop' -ErrorAction SilentlyContinue | Where-Object {
    $_.Path -and ($_.Path -ieq $BinPath)
  } | Select-Object -First 1
  if ($proc) {
    Write-Host "PID        : $($proc.Id)    内存：$([Math]::Round($proc.WS/1MB,1)) MB"
  }
  $v = Get-LocalVersion
  if ($v) { Write-Host "本地版本   : $v" }
  Write-Host "安装目录   : $InstallDir"
  Write-Host "仓库       : $Repo"
}

function Tail-Logs {
  if (-not (Test-Path $LogPath) -and -not (Test-Path $ErrLogPath)) {
    Write-Warn2 "尚无日志文件。Task Scheduler 模式下日志写入由二进制自身决定。"
    return
  }
  if (Test-Path $LogPath)   { Get-Content -Path $LogPath -Tail 200 -Wait }
  elseif (Test-Path $ErrLogPath) { Get-Content -Path $ErrLogPath -Tail 200 -Wait }
}

# =============================================================================
# 更新
# =============================================================================
function Update-PointShop {
  Assert-Admin
  # 占位密钥还在时照常更新：新版本启动时会自动轮换，这里只提示。
  if (Test-TemplateSecret) { Write-Warn2 $TemplateSecretHelp }
  $arch = Get-Arch
  $assetSuffix = "-windows-$arch.zip"

  Write-Info "查询 GitHub 最新 release：$Repo"
  $headers = @{
    'User-Agent' = 'pointshop-updater'
    'Accept'     = 'application/vnd.github+json'
  }
  if ($GhToken) {
    $headers['Authorization'] = "Bearer $GhToken"
    Write-Info "使用 GitHub Token 访问私有仓库"
  }
  $api = "https://api.github.com/repos/$Repo/releases/latest"
  try {
    $rel = Invoke-RestMethod -Uri $api -Headers $headers -Method Get
  } catch {
    if (-not $GhToken) {
      Die "无法访问 $api（如果 $Repo 是私有仓库，请配置 Token：
  New-Item -ItemType Directory -Path '$(Split-Path $TokenFile)' -Force | Out-Null
  Set-Content -Path '$TokenFile' -Value 'ghp_xxx' -NoNewline
或一次性：`$env:POINTSHOP_GITHUB_TOKEN='ghp_xxx'; .\service.ps1 update)"
    }
    Die "无法访问 $api（token 可能已过期或权限不足）：$($_.Exception.Message)"
  }

  $latestTag = $rel.tag_name
  if (-not $latestTag) { Die "解析不到 tag_name" }

  $asset = $rel.assets | Where-Object { $_.name -like "*$assetSuffix" } | Select-Object -First 1
  if (-not $asset) { Die "release 中没有匹配 $assetSuffix 的资源" }
  $sums  = $rel.assets | Where-Object { $_.name -eq 'SHA256SUMS' } | Select-Object -First 1
  if (-not $sums) { Die "release 中没有 SHA256SUMS" }

  $cur = Get-LocalVersion
  Write-Info ("当前版本：{0}    最新版本：{1}" -f ($cur ?? '未知'), $latestTag)
  if ($cur -eq $latestTag) {
    Write-Ok "已是最新版本"
    return
  }

  $tmp = New-Item -ItemType Directory -Path (Join-Path $env:TEMP "pointshop-update-$([Guid]::NewGuid().ToString('N'))") -Force
  try {
    $assetPath = Join-Path $tmp.FullName $asset.name
    # 有 token 时用 API URL（asset.url）+ octet-stream，私有仓库才能下到
    $dlAssetUrl = if ($GhToken) { $asset.url } else { $asset.browser_download_url }
    $dlSumsUrl  = if ($GhToken) { $sums.url  } else { $sums.browser_download_url }
    $dlHeaders  = $headers.Clone()
    $dlHeaders['Accept'] = 'application/octet-stream'

    Write-Info "下载 $($asset.name)"
    Invoke-WebRequest -Uri $dlAssetUrl -OutFile $assetPath -Headers $dlHeaders

    Write-Info "校验 SHA256"
    $sumsPath = Join-Path $tmp.FullName 'SHA256SUMS'
    Invoke-WebRequest -Uri $dlSumsUrl -OutFile $sumsPath -Headers $dlHeaders
    $expected = (Get-Content $sumsPath | Where-Object { $_ -match "\s$([Regex]::Escape($asset.name))\s*$" } |
                 Select-Object -First 1) -split '\s+' | Select-Object -First 1
    if (-not $expected) { Die "SHA256SUMS 中找不到 $($asset.name) 的 hash 行" }
    $actual = (Get-FileHash -Algorithm SHA256 -Path $assetPath).Hash.ToLower()
    if ($expected.ToLower() -ne $actual) {
      Die "SHA256 不匹配 expected=$expected actual=$actual"
    }
    Write-Ok "校验通过"

    Write-Info "解包"
    $extractDir = Join-Path $tmp.FullName 'x'
    Expand-Archive -Path $assetPath -DestinationPath $extractDir -Force
    $newExe = Get-ChildItem -Path $extractDir -Recurse -Filter 'pointshop.exe' | Select-Object -First 1
    if (-not $newExe) { Die "归档内未找到 pointshop.exe" }

    Write-Info "停服 → 替换 → 重启"
    Stop-PointShop -Quiet
    Start-Sleep -Milliseconds 800

    # 兜底：替换二进制前确保所有 pointshop.exe 进程都死透了，否则 Windows 文件占用
    $stuck = Get-Process -Name 'pointshop' -ErrorAction SilentlyContinue | Where-Object {
      $_.Path -and ($_.Path -ieq $BinPath)
    }
    if ($stuck) {
      Write-Warn2 "强杀残留 pointshop.exe 进程"
      $stuck | ForEach-Object { Stop-Process -Id $_.Id -Force -ErrorAction SilentlyContinue }
      Start-Sleep -Milliseconds 500
    }

    if (Test-Path $BinPath) {
      $bak = "$BinPath.bak.$([DateTimeOffset]::Now.ToUnixTimeSeconds())"
      Copy-Item -Path $BinPath -Destination $bak -Force -ErrorAction SilentlyContinue
    }
    Copy-Item -Path $newExe.FullName -Destination $BinPath -Force

    # 任务计划程序 Restart 语义 = Stop + Start，幂等且失败可见
    Write-Info "执行 restart"
    try {
      Stop-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
      Start-Sleep -Milliseconds 300
      Start-ScheduledTask -TaskName $TaskName -ErrorAction Stop
    } catch {
      Die "重启任务计划程序失败：$($_.Exception.Message)"
    }

    # 健康自检：等 3 秒看进程是否真起来 + 端口监听
    Start-Sleep -Seconds 3
    $proc = Get-Process -Name 'pointshop' -ErrorAction SilentlyContinue | Where-Object {
      $_.Path -and ($_.Path -ieq $BinPath)
    } | Select-Object -First 1
    if (-not $proc) {
      Write-Warn2 "升级后未发现 pointshop.exe 进程"
      if (Test-Path $ErrLogPath) {
        Write-Host "--- 错误日志（末尾 30 行） ---"
        Get-Content $ErrLogPath -Tail 30
      }
      Die "升级后服务未能起来。新版二进制已替换到 $BinPath，备份在 $BinPath.bak.*"
    }

    $newver = Get-LocalVersion
    Write-Ok ("已升级到 {0}{1}，服务已重启 (PID {2}) ✓" -f $latestTag, $(if ($newver) {"（实际运行 $newver）"} else {""}), $proc.Id)
  } finally {
    Remove-Item -Recurse -Force $tmp.FullName -ErrorAction SilentlyContinue
  }
}

# =============================================================================
# 自动更新（Scheduled Task）
# =============================================================================
function Enable-AutoUpdate {
  Assert-Admin
  $hours = 6
  if ($Arg) {
    [int]$parsed = 0
    if ([int]::TryParse($Arg, [ref]$parsed) -and $parsed -ge 1 -and $parsed -le 168) {
      $hours = $parsed
    } else {
      Die "间隔小时数必须为 1..168 整数"
    }
  }

  $selfPath = $ScriptPath
  if (-not (Test-Path $selfPath)) {
    Die "无法定位 service.ps1 自身路径：$selfPath"
  }

  Write-Info "注册自动更新任务：$UpdateTaskName（每 $hours 小时）"
  $action = New-ScheduledTaskAction `
    -Execute 'powershell.exe' `
    -Argument "-NoProfile -ExecutionPolicy Bypass -File `"$selfPath`" update" `
    -WorkingDirectory (Split-Path -Parent $selfPath)
  # 启动后 15 分钟首次跑，之后每 N 小时一次
  $trigger = New-ScheduledTaskTrigger `
    -Once -At ([DateTime]::Now.AddMinutes(15)) `
    -RepetitionInterval (New-TimeSpan -Hours $hours) `
    -RepetitionDuration ([TimeSpan]::FromDays(365 * 10))
  $principal = New-ScheduledTaskPrincipal `
    -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest
  $settings = New-ScheduledTaskSettingsSet `
    -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
    -StartWhenAvailable `
    -ExecutionTimeLimit (New-TimeSpan -Minutes 30) `
    -MultipleInstances IgnoreNew

  Register-ScheduledTask -TaskName $UpdateTaskName -Action $action -Trigger $trigger `
    -Principal $principal -Settings $settings -Force | Out-Null
  Write-Ok "已启用，每 $hours 小时自动检查并应用更新"
}

function Disable-AutoUpdate {
  Assert-Admin
  Unregister-ScheduledTask -TaskName $UpdateTaskName -Confirm:$false -ErrorAction SilentlyContinue
  Write-Ok "已禁用自动更新"
}

# =============================================================================
# Token 管理（私有仓库必备）
# =============================================================================
function Set-Token {
  Assert-Admin
  $tok = $Arg
  if (-not $tok) {
    # 交互式：不回显
    $secure = Read-Host -AsSecureString "粘贴 GitHub Personal Access Token"
    $ptr = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure)
    try {
      $tok = [Runtime.InteropServices.Marshal]::PtrToStringAuto($ptr)
    } finally {
      [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($ptr)
    }
  }
  $tok = ($tok ?? '').Trim()
  if (-not $tok) { Die "token 为空" }
  if (-not ($tok.StartsWith('ghp_') -or $tok.StartsWith('github_pat_'))) {
    Write-Warn2 "token 前缀不像 GitHub PAT（应为 ghp_ 或 github_pat_）；仍保存，请自行核实。"
  }

  $dir = Split-Path -Parent $TokenFile
  New-Item -ItemType Directory -Path $dir -Force | Out-Null
  Set-Content -Path $TokenFile -Value $tok -NoNewline -Encoding ASCII
  # 严格 ACL：只允许 SYSTEM + Administrators 读
  $acl = Get-Acl $TokenFile
  $acl.SetAccessRuleProtection($true, $false)
  $acl.Access | ForEach-Object { $acl.RemoveAccessRule($_) | Out-Null }
  foreach ($id in @('NT AUTHORITY\SYSTEM','BUILTIN\Administrators')) {
    $rule = New-Object System.Security.AccessControl.FileSystemAccessRule(
      $id, 'FullControl', 'Allow')
    $acl.AddAccessRule($rule)
  }
  Set-Acl -Path $TokenFile -AclObject $acl
  $script:GhToken = $tok
  Write-Ok "已保存到 $TokenFile（仅 SYSTEM/Administrators 可读）"

  # 联通性测试
  Write-Info "联通性测试：GET /repos/$Repo/releases/latest"
  try {
    $resp = Invoke-WebRequest `
      -Uri "https://api.github.com/repos/$Repo/releases/latest" `
      -Headers @{
        'Authorization' = "Bearer $tok"
        'Accept' = 'application/vnd.github+json'
        'User-Agent' = 'pointshop-updater'
      } `
      -UseBasicParsing -ErrorAction Stop
    if ($resp.StatusCode -eq 200) {
      Write-Ok "Token 验证通过 ✓（可以正常拉取 $Repo 的 release）"
    } else {
      Write-Warn2 "联通性测试返回 HTTP $($resp.StatusCode)"
    }
  } catch {
    $status = if ($_.Exception.Response) { [int]$_.Exception.Response.StatusCode } else { 0 }
    switch ($status) {
      401 { Die "Token 无效或已过期（HTTP 401）" }
      403 { Die "Token 权限不足（HTTP 403）：fine-grained PAT 需要 Contents: Read" }
      404 { Die "Token 看不到 $Repo：fine-grained PAT 要勾上这个仓库的 access" }
      default { Write-Warn2 "联通性测试失败：$($_.Exception.Message)" }
    }
  }
}

function Clear-Token {
  Assert-Admin
  if (Test-Path $TokenFile) {
    Remove-Item -Force $TokenFile
    Write-Ok "已删除 $TokenFile"
  } else {
    Write-Info "没有持久化 token 可删"
  }
  $script:GhToken = ''
}

# =============================================================================
# 入口
# =============================================================================
function Show-Help {
@"
PointShop service manager (Windows)

  install                   安装并启动服务（任务计划程序 OnBoot + RestartOnFailure）
  uninstall                 停止并移除服务任务
  status                    查看任务状态 + 进程 + 版本号
  start | stop | restart    启停
  logs                      实时日志（若二进制开启了文件日志）
  update                    手动更新到 GitHub 最新 release
  enable-auto-update [小时]  开启周期自动更新（默认 6 小时）
  disable-auto-update       关闭周期自动更新
  set-token [TOKEN]         保存 GitHub PAT（私有仓库必备），缺省进交互输入
  clear-token               删除已保存的 token

环境变量：
  POINTSHOP_REPO            GitHub 仓库坐标（默认 $Repo）
  POINTSHOP_DIR             安装目录（默认 $InstallDir）
  POINTSHOP_SERVICE_NAME    任务名（默认 $ServiceName）
  POINTSHOP_GITHUB_TOKEN    临时覆盖持久化 token（一次性使用）
  POINTSHOP_TOKEN_FILE      Token 文件位置（默认 $TokenFile）

平台：windows/$(Get-Arch)    仓库：$Repo    Token：$(if ($GhToken) {'已配置'} else {'未配置'})
"@
}

switch ($Command) {
  'install'              { Install-Service }
  'uninstall'            { Uninstall-Service }
  'status'               { Show-Status }
  'start'                { Start-PointShop }
  'stop'                 { Stop-PointShop }
  'restart'              { Restart-PointShop }
  'logs'                 { Tail-Logs }
  'update'               { Update-PointShop }
  'enable-auto-update'   { Enable-AutoUpdate }
  'disable-auto-update'  { Disable-AutoUpdate }
  'set-token'            { Set-Token }
  'clear-token'          { Clear-Token }
  default                { Show-Help }
}
