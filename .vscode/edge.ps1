#requires -Version 7.2
$ErrorActionPreference = 'Stop'
$url = 'http://127.0.0.1:5173/'
$endpoint = 'http://127.0.0.1:9223'
$profile = Join-Path (Split-Path -Parent $PSScriptRoot) 'tmp\debug\edge'

# 只复用本项目独立配置目录中的浏览器。
function Get-DebugBrowser {
    $listener = Get-NetTCPConnection -LocalPort 9223 -State Listen -ErrorAction SilentlyContinue
    if (!$listener) { return }
    $process = Get-CimInstance Win32_Process -Filter "ProcessId=$($listener.OwningProcess)"
    $argsText = "$($process.CommandLine) ".Replace('"', '').Replace('/', '\')
    if ($process.Name -ne 'msedge.exe' -or
        !$argsText.Contains("--user-data-dir=$profile ", [StringComparison]::OrdinalIgnoreCase)) {
        throw '端口 9223 已被其他程序使用。'
    }
    return $process
}

function Get-ProjectPage {
    $tabs = Invoke-RestMethod "$endpoint/json/list" -NoProxy -TimeoutSec 2
    foreach ($tab in $tabs) {
        if ($tab.type -eq 'page' -and $tab.url.StartsWith($url)) { return $tab }
    }
}

if (Get-DebugBrowser) {
    $page = Get-ProjectPage
    if ($page) {
        Invoke-WebRequest "$endpoint/json/activate/$($page.id)" -NoProxy -TimeoutSec 3 | Out-Null
    } else {
        Invoke-RestMethod "$endpoint/json/new?$url" -Method Put -NoProxy -TimeoutSec 3 | Out-Null
    }
} else {
    # Edge 从管理员会话启动时可能切换进程。等调试页面就绪后再交给 VS Code。
    $edge = Join-Path ${env:ProgramFiles(x86)} 'Microsoft\Edge\Application\msedge.exe'
    if (!(Test-Path -LiteralPath $edge)) {
        $edge = Join-Path $env:ProgramFiles 'Microsoft\Edge\Application\msedge.exe'
    }
    if (!(Test-Path -LiteralPath $edge)) { throw '请先安装 Microsoft Edge。' }
    Start-Process -FilePath $edge -ArgumentList @(
        "--user-data-dir=`"$profile`"", '--remote-debugging-port=9223',
        '--no-first-run', '--no-default-browser-check', $url
    )
    $deadline = [DateTime]::UtcNow.AddSeconds(25)
    do {
        Start-Sleep -Milliseconds 250
        try {
            if (Get-ProjectPage) { break }
        } catch [System.Net.Http.HttpRequestException] {
            continue
        }
    } while ([DateTime]::UtcNow -lt $deadline)
    if (!(Get-DebugBrowser) -or !(Get-ProjectPage)) { throw 'Edge 调试页面未在 25 秒内就绪。' }
}
