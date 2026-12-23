#requires -Version 7.2
# Air 每次编译成功后启动一代调试进程，重新编译或终止任务时由 Air 整体回收。
$ErrorActionPreference = 'Stop'
$dir = Join-Path (Split-Path -Parent $PSScriptRoot) 'tmp/debug'
$serverPath = Join-Path $dir 'server.exe'
$start = [Diagnostics.ProcessStartInfo]::new((Join-Path $dir 'dlv.exe'))
$start.WorkingDirectory = Split-Path -Parent $PSScriptRoot
$start.Arguments = 'exec ./tmp/debug/server.exe --headless --listen=127.0.0.1:23451 --accept-multiclient --continue'

function Wait-BackendStart([Diagnostics.Process]$Delve) {
    # Delve 还会启动遥测子进程，仅跟踪本次启动的工作区后端。
    $deadline = [DateTime]::UtcNow.AddSeconds(15)
    do {
        foreach ($process in Get-Process -Name server -ErrorAction SilentlyContinue) {
            if ($process.Parent.Id -eq $Delve.Id -and $process.Path -eq $serverPath) {
                return $process
            }
        }
    } until ($Delve.WaitForExit(100) -or [DateTime]::UtcNow -ge $deadline)
}

$delay = 1
while ($true) {
    $delve = [Diagnostics.Process]::Start($start)
    $server = $null
    try {
        $server = Wait-BackendStart $delve
        if ($server) {
            # 断点会暂停 HTTP 响应，进程退出才表示本轮调试结束。
            $server.WaitForExit()
            Write-Host "后端进程 $($server.Id) 已退出，退出码 $($server.ExitCode)。"
            if (($server.ExitTime - $server.StartTime).TotalSeconds -ge 10) { $delay = 1 }
        } elseif ($delve.HasExited) {
            throw "Delve 启动失败，退出码 $($delve.ExitCode)，请检查上方日志。"
        } else {
            Write-Warning '未捕获到后端进程，请检查启动日志。'
        }
    } finally {
        # 多客户端模式下，目标退出后 Delve 仍持有调试端口。
        if (!$delve.HasExited) {
            $delve.Kill($true)
            $delve.WaitForExit()
        }
        if ($server) { $server.Dispose() }
        $delve.Dispose()
    }

    Write-Host "将在 $delay 秒后重新启动后端，服务就绪后可按 F5 重新附加。"
    Start-Sleep -Seconds $delay
    $delay = [Math]::Min(30, $delay * 2)
}
