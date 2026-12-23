#requires -Version 7.2
param(
    [Parameter(Mandatory)][ValidateSet('web', 'api')] [string]$Service,
    [switch]$InstallOnly
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Set-Location -LiteralPath $root

function Install-WebDependencies {
    if (!(Get-Command node.exe -ErrorAction SilentlyContinue) -or
        !(Get-Command npm.cmd -ErrorAction SilentlyContinue)) {
        throw '请安装 Node.js 24（含 npm）并重启 VS Code。'
    }
    if (Test-Path -LiteralPath 'frontend/node_modules/.bin/vite.cmd') {
        npm.cmd --prefix frontend ls --depth=0 --include=dev --silent | Out-Null
        if ($LASTEXITCODE -eq 0) { return }
    }
    Write-Host '正在按 package-lock.json 安装前端依赖…'
    npm.cmd --prefix frontend ci --include=dev --no-audit --no-fund
    if ($LASTEXITCODE) { throw '前端依赖安装失败，请检查上面的 npm 输出。' }
}

function Install-GoTools {
    if (!(Get-Command go.exe -ErrorAction SilentlyContinue)) {
        throw '请安装 Go 1.26 及以上版本并重启 VS Code。'
    }
    $env:GOTOOLCHAIN = go env GOVERSION
    if ($LASTEXITCODE) { throw '无法加载 go.mod 指定的 Go 工具链。' }
    $compiler = go env CC
    if (!(Get-Command $compiler -ErrorAction SilentlyContinue)) {
        throw "SQLite 需要 C 编译器，请安装 MinGW-w64 并将 $compiler 加入 PATH。"
    }

    # 与后端共用 Go 工具链，确保 Delve 能读取本次构建的调试符号。
    $env:GOBIN = [IO.Directory]::CreateDirectory((Join-Path $root 'tmp/debug')).FullName
    $tools = @{
        air = 'github.com/air-verse/air@v1.63.4'
        dlv = 'github.com/go-delve/delve/cmd/dlv@v1.26.3'
    }
    foreach ($name in $tools.Keys) {
        if (Test-Path -LiteralPath "$env:GOBIN/$name.exe" -PathType Leaf) { continue }
        Write-Host "正在安装 $($tools[$name])…"
        go install $tools[$name]
        if ($LASTEXITCODE) { throw "$name 安装失败，请检查上面的 Go 输出。" }
    }
}

# 既可在 VS Code 中启动，也可附加到此工作区已经启动的调试进程。
$port = if ($Service -eq 'web') { 5173 } else { 18083 }
$listeners = [System.Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties().GetActiveTcpListeners()
if (!$InstallOnly -and $listeners.Port -contains $port) {
    $path = if ($Service -eq 'web') { '/@vite/client' } else { '/health' }
    $reply = Invoke-WebRequest "http://127.0.0.1:${port}$path" -NoProxy -TimeoutSec 5
    if ($Service -eq 'web' -and $reply.Content -match 'createHotContext') {
        Write-Host 'Vite ready: http://127.0.0.1:5173/'
        exit 0
    }
    if ($Service -eq 'api' -and $listeners.Port -contains 23451 -and ($reply.Content | ConvertFrom-Json).status -eq 'ok') {
        Write-Host 'Server is running at 127.0.0.1:18083'
        exit 0
    }
    throw "本机端口 $port 已被占用，请先检查对应进程。"
}

if ($Service -eq 'web') {
    Install-WebDependencies
    if ($InstallOnly) { exit 0 }
    $env:VITE_DEV_PROXY_TARGET = 'http://127.0.0.1:18083'
    npm.cmd --prefix frontend run dev -- --host 127.0.0.1 --port 5173 --strictPort
    exit $LASTEXITCODE
}

$env:CGO_ENABLED = '1'
Install-GoTools
if ($InstallOnly) { exit 0 }
if ($listeners.Port -contains 23451) { throw 'Go 调试端口 23451 已被占用。' }
$env:PATH = "$env:GOBIN;$env:PATH"
$env:CGO_CFLAGS = '-Wno-deprecated-declarations'
$env:GOLANG_PROTOBUF_REGISTRATION_CONFLICT = 'warn'
$env:ENV_FILE = Join-Path $root '.env.lite.example'
$env:SERVER_HOST = '127.0.0.1'
$env:SERVER_PORT = '18083'
$env:GIN_MODE = 'debug'
$env:LOG_LEVEL = 'info'
$env:DB_DRIVER = 'sqlite'
$env:RETRIEVE_DRIVER = 'sqlite'
$env:STREAM_MANAGER_TYPE = 'memory'
$env:STORAGE_TYPE = 'local'
$env:WEKNORA_SANDBOX_MODE = 'disabled'
$env:DB_PATH = './tmp/debug/weknora.db'
$env:LOCAL_STORAGE_BASE_DIR = './tmp/debug/files'

# 本机调试库使用独立凭据，保存代码重启后登录保持有效。
$keyFile = Join-Path $env:GOBIN 'local.keys'
if (!(Test-Path -LiteralPath $keyFile)) {
    $keys = [Security.Cryptography.RandomNumberGenerator]::GetBytes(48)
    [IO.File]::WriteAllText($keyFile, [Convert]::ToHexString($keys))
}
$keys = [IO.File]::ReadAllText($keyFile)
$env:SYSTEM_AES_KEY = $keys.Substring(0, 32)
$env:JWT_SECRET = $keys.Substring(32)
air.exe -c .vscode/air.windows.toml
exit $LASTEXITCODE
