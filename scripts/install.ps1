<#
.SYNOPSIS
    HS-PRX Windows 一键安装脚本（支持个人版、机器级/系统服务版、便携版与无头版）。

.DESCRIPTION
    从 GitHub Releases 自动检测架构（amd64 / arm64），下载 SHA256SUMS.txt 校验清单与目标安装包，
    严格校验 SHA-256 后执行安装。严禁绕过校验或从不受信任位置提权。

.EXAMPLE
    # 默认：免管理员安装个人桌面版（%LOCALAPPDATA%\Programs\HS-PRX）
    irm https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.ps1 | iex

.EXAMPLE
    # 管理员终端：安装机器级版本并注册 Windows 系统服务（含 Wintun TUN 权限）
    & ([scriptblock]::Create((irm https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.ps1))) -Scope System -InstallService -EnableTUN

.EXAMPLE
    # 仅安装无头 CLI/服务版到指定目录
    & ([scriptblock]::Create((irm https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.ps1))) -Headless -InstallDir "$env:LOCALAPPDATA\HS-PRX-CLI"
#>
[CmdletBinding()]
param(
    [ValidateSet("User", "System")]
    [string]$Scope = "User",

    [switch]$Portable,
    [switch]$Headless,
    [switch]$InstallService,
    [switch]$EnableTUN,
    [switch]$VerifyOnly,
    [switch]$Interactive,

    [string]$Version = "",
    [string]$Mirror = "",
    [string]$InstallDir = ""
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

$Repo = "6667084/HS-PRX"

function Write-Info([string]$Msg) { Write-Host "[HS-PRX] $Msg" -ForegroundColor Cyan }
function Write-Ok([string]$Msg)   { Write-Host "[HS-PRX] $Msg" -ForegroundColor Green }
function Write-Warn([string]$Msg) { Write-Host "[HS-PRX] $Msg" -ForegroundColor Yellow }

function Test-IsAdmin {
    $id = [Security.Principal.WindowsIdentity]::GetCurrent()
    $p = New-Object Security.Principal.WindowsPrincipal($id)
    return $p.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}

function Get-WindowsGoArch {
    $arch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
    switch ($arch) {
        "x64"   { return "amd64" }
        "arm64" { return "arm64" }
        default { throw "不支持的 Windows CPU 架构：$arch（仅支持 x64 / arm64）" }
    }
}

function Apply-Mirror([string]$Url) {
    $m = $Mirror.Trim()
    if ([string]::IsNullOrEmpty($m)) { return $Url }
    if ($m -notmatch '^https?://') { $m = "https://$m" }
    return ($m.TrimEnd('/') + "/" + $Url)
}

function Resolve-TargetVersion {
    if (-not [string]::IsNullOrWhiteSpace($Version)) {
        return $Version.Trim().TrimStart('v')
    }
    $apiUrl = "https://api.github.com/repos/$Repo/releases/latest"
    Write-Info "正在查询最新版本（$Repo）..."
    $headers = @{ "User-Agent" = "HS-PRX-Installer"; "Accept" = "application/vnd.github+json" }
    $rel = Invoke-RestMethod -Uri $apiUrl -Headers $headers -TimeoutSec 25
    if (-not $rel.tag_name) {
        throw "无法从 GitHub Releases 解析最新版本号"
    }
    return ([string]$rel.tag_name).TrimStart('v')
}

function Parse-ChecksumsStrict([string]$Path) {
    $map = @{}
    $lines = Get-Content -Path $Path -Encoding UTF8
    $lineNo = 0
    foreach ($raw in $lines) {
        $lineNo++
        $line = $raw.Trim()
        if ([string]::IsNullOrEmpty($line) -or $line.StartsWith("#")) { continue }
        $parts = $line -split '\s+', 2
        if ($parts.Count -lt 2) { throw "SHA256SUMS.txt 第 $lineNo 行格式无效" }
        $hash = $parts[0].Trim().ToLowerInvariant()
        $name = $parts[1].Trim().TrimStart('*')
        if ($hash -notmatch '^[0-9a-f]{64}$') { throw "SHA256SUMS.txt 第 $lineNo 行 SHA-256 摘要无效" }
        if ([string]::IsNullOrEmpty($name) -or $name.Contains("/") -or $name.Contains("\")) {
            throw "SHA256SUMS.txt 第 $lineNo 行文件名无效：$name"
        }
        $key = $name.ToLowerInvariant()
        if ($map.ContainsKey($key)) {
            throw "SHA256SUMS.txt 包含重复或大小写冲突条目：$name"
        }
        $map[$key] = $hash
    }
    if ($map.Count -eq 0) { throw "SHA256SUMS.txt 为空" }
    return $map
}

if (($Headless -or $Portable) -and ($InstallService -or $EnableTUN)) {
    throw "参数冲突：-Headless / -Portable 归档模式不支持同时使用 -InstallService 或 -EnableTUN。注册 Windows 系统服务请使用机器级安装包（-Scope System -InstallService [-EnableTUN]），以安装至受管理员保护的 Program Files 目录。"
}
if ($Scope -eq "System" -and -not $VerifyOnly -and -not (Test-IsAdmin)) {
    throw "安装机器级版本或 Windows 系统服务（-Scope System）需要管理员权限。请右键以「管理员身份运行」PowerShell 后重试。"
}
if (($InstallService -or $EnableTUN) -and $Scope -ne "System") {
    Write-Warn "检测到 -InstallService / -EnableTUN，自动切换为机器级安装（-Scope System）"
    $Scope = "System"
    if (-not $VerifyOnly -and -not (Test-IsAdmin)) {
        throw "注册 Windows 系统服务需要管理员权限，请在管理员 PowerShell 中运行。"
    }
}

$Arch = Get-WindowsGoArch
$Ver = Resolve-TargetVersion
$Tag = "v$Ver"
$BaseUrl = "https://github.com/$Repo/releases/download/$Tag"

if ($Headless) {
    $AssetName = "hs-prx-$Ver-windows-$Arch-headless.zip"
} elseif ($Portable) {
    $AssetName = "hs-prx-$Ver-windows-$Arch.zip"
} elseif ($Scope -eq "System") {
    $AssetName = "HS-PRX-$Ver-windows-$Arch-machine-setup.exe"
} else {
    $AssetName = "HS-PRX-$Ver-windows-$Arch-setup.exe"
}

$TmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("hs-prx-install-" + [Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $TmpDir -Force | Out-Null

try {
    $SumsPath = Join-Path $TmpDir "SHA256SUMS.txt"
    $AssetPath = Join-Path $TmpDir $AssetName

    Write-Info "目标版本：HS-PRX v$Ver（windows/$Arch），安装包：$AssetName"
    Write-Info "正在从官方 GitHub 下载 SHA256SUMS.txt 校验清单..."
    try {
        Invoke-WebRequest -Uri "$BaseUrl/SHA256SUMS.txt" -OutFile $SumsPath -UseBasicParsing -TimeoutSec 25
    } catch {
        if ([string]::IsNullOrWhiteSpace($Mirror)) { throw }
        Write-Warn "直连官方 GitHub 获取 SHA256SUMS.txt 失败，回退至镜像下载校验清单（请确认镜像可信）..."
        Invoke-WebRequest -Uri (Apply-Mirror "$BaseUrl/SHA256SUMS.txt") -OutFile $SumsPath -UseBasicParsing -TimeoutSec 25
    }
    $Checksums = Parse-ChecksumsStrict -Path $SumsPath

    $ExpectedHash = $Checksums[$AssetName.ToLowerInvariant()]
    if ([string]::IsNullOrEmpty($ExpectedHash)) {
        throw "SHA256SUMS.txt 中未找到 $AssetName 的校验记录，已中止安装。"
    }

    Write-Info "正在下载 $AssetName ..."
    Invoke-WebRequest -Uri (Apply-Mirror "$BaseUrl/$AssetName") -OutFile $AssetPath -UseBasicParsing

    $ActualHash = (Get-FileHash -Algorithm SHA256 -Path $AssetPath).Hash.ToLowerInvariant()
    if ($ActualHash -ne $ExpectedHash) {
        throw "SHA-256 校验失败！期望 $ExpectedHash，实得 $ActualHash。已删除下载文件并中止安装。"
    }
    Write-Ok "SHA-256 校验通过：$ActualHash"

    if ($VerifyOnly) {
        Write-Ok "已完成仅校验模式（-VerifyOnly），未执行安装。"
        return
    }

    if ($Headless -or $Portable) {
        if ([string]::IsNullOrWhiteSpace($InstallDir)) {
            if ($Scope -eq "System") {
                $InstallDir = Join-Path $env:ProgramFiles "HS-PRX"
            } else {
                $InstallDir = Join-Path $env:LOCALAPPDATA "Programs\HS-PRX"
            }
        }
        Write-Info "正在解压至 $InstallDir ..."
        New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
        Expand-Archive -Path $AssetPath -DestinationPath $InstallDir -Force
        Write-Ok "已解压安装至 $InstallDir"
        Write-Host "  命令行入口：$(Join-Path $InstallDir 'hs-prx.exe')"
        if (-not $Headless) {
            Write-Host "  桌面端入口：$(Join-Path $InstallDir 'HS-PRX-Desktop.exe')"
        }
        return
    }

    $InstallerArgs = @()
    if (-not $Interactive) {
        $InstallerArgs += @(
            "/VERYSILENT",
            "/SUPPRESSMSGBOXES",
            "/SP-",
            "/NORESTART",
            "/RESTARTEXITCODE=3010",
            "/NORESTARTAPPLICATIONS",
            "/NOFORCECLOSEAPPLICATIONS"
        )
        if (-not [string]::IsNullOrWhiteSpace($InstallDir)) {
            $InstallerArgs += "/DIR=$InstallDir"
        }
    }

    Write-Info "正在运行安装包（$AssetName）..."
    $proc = Start-Process -FilePath $AssetPath -ArgumentList $InstallerArgs -Wait -PassThru
    if ($proc.ExitCode -ne 0 -and $proc.ExitCode -ne 3010) {
        throw "安装包退出码异常：$($proc.ExitCode)"
    }
    Write-Ok "HS-PRX v$Ver 安装完成！"

    if ($Scope -eq "System" -and ($InstallService -or $EnableTUN)) {
        $SvcDir = if (-not [string]::IsNullOrWhiteSpace($InstallDir)) { $InstallDir } else { Join-Path $env:ProgramFiles "HS-PRX" }
        $CliExe = Join-Path $SvcDir "hs-prx.exe"
        if (-not (Test-Path $CliExe)) {
            throw "未找到 $CliExe，无法注册 Windows 系统服务"
        }
        $svcArgs = @("--scope", "system", "daemon", "install", "--system")
        if ($EnableTUN) { $svcArgs += "--tun" }
        Write-Info "正在注册并启动 Windows 系统服务（TUN=$($EnableTUN.IsPresent)）..."
        & $CliExe @svcArgs
        if ($LASTEXITCODE -ne 0) {
            throw "注册 Windows 系统服务失败（退出码 $LASTEXITCODE）"
        }
        Write-Ok "Windows 系统服务已注册并运行。"
    }
}
finally {
    if (Test-Path $TmpDir) {
        Remove-Item -Path $TmpDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}
