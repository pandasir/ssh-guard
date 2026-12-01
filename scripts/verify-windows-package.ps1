param(
    [Parameter(Mandatory = $true)][string]$Installer,
    [Parameter(Mandatory = $true)][string]$Portable
)
$ErrorActionPreference = 'Stop'

$root = Join-Path $env:RUNNER_TEMP ('ssh-guard-v120-smoke-' + [guid]::NewGuid().ToString('N'))
$installDir = Join-Path $root 'installed'
$portableDir = Join-Path $root 'portable'
New-Item -ItemType Directory -Path $root, $portableDir -Force | Out-Null
try {
    $setup = Start-Process -FilePath (Resolve-Path $Installer).Path -ArgumentList @('/S', "/D=$installDir") -Wait -PassThru
    if ($setup.ExitCode -ne 0) { throw "Installer exited with $($setup.ExitCode)" }
    $installed = Join-Path $installDir 'SSH-Guard.exe'
    if (-not (Test-Path $installed)) { throw "Installer did not create $installed" }
    $single = Join-Path $portableDir 'SSH-Guard.exe'
    Copy-Item (Resolve-Path $Portable).Path $single

    foreach ($entry in @(@('installer', $installed), @('portable', $single))) {
        $env:SSH_GUARD_DATA_DIR = Join-Path $root ("vault-" + $entry[0])
        $process = Start-Process -FilePath $entry[1] -PassThru
        try {
            $ready = $false
            for ($i = 0; $i -lt 30; $i++) {
                Start-Sleep -Seconds 1
                $process.Refresh()
                if ($process.HasExited) { throw "$($entry[0]) exited during startup: $($process.ExitCode)" }
                if ($process.MainWindowHandle -ne 0 -and (Test-Path (Join-Path $env:SSH_GUARD_DATA_DIR 'ssh_guard.db'))) {
                    $ready = $true
                    break
                }
            }
            if (-not $ready) { throw "$($entry[0]) did not open a window and initialize its vault" }
            Write-Host "$($entry[0]) opened its native window and initialized its isolated vault"
        } finally {
            if (-not $process.HasExited) { Stop-Process -Id $process.Id -Force }
            $process.WaitForExit()
        }
    }
} finally {
    Remove-Item Env:SSH_GUARD_DATA_DIR -ErrorAction SilentlyContinue
    Remove-Item $root -Recurse -Force -ErrorAction SilentlyContinue
}
