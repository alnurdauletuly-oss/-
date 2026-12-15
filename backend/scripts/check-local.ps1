$ErrorActionPreference = 'Stop'

function Find-Tool {
    param([string]$Name, [string]$Fallback)
    $command = Get-Command $Name -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($command) { return $command.Source }
    if ($Fallback -and (Test-Path -LiteralPath $Fallback -PathType Leaf)) { return $Fallback }
    throw "Required tool not found: $Name. See backend/README.md."
}

function Get-LoopbackPort {
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
    $listener.Start()
    try { return $listener.LocalEndpoint.Port }
    finally { $listener.Stop() }
}

function Invoke-Checked {
    param([string]$Path, [string[]]$Arguments, [string]$Description)
    & $Path @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Description failed (exit $LASTEXITCODE)." }
}

$backend = Split-Path -Parent $PSScriptRoot
$pgBin = Join-Path $env:ProgramFiles 'PostgreSQL\17\bin'
$go = Find-Tool 'go.exe' (Join-Path $env:ProgramFiles 'Go\bin\go.exe')
$initdb = Find-Tool 'initdb.exe' (Join-Path $pgBin 'initdb.exe')
$pgCtl = Find-Tool 'pg_ctl.exe' (Join-Path $pgBin 'pg_ctl.exe')
$psql = Find-Tool 'psql.exe' (Join-Path $pgBin 'psql.exe')
$node = Find-Tool 'node.exe' (Join-Path $env:ProgramFiles 'nodejs\node.exe')
$edge = Find-Tool 'msedge.exe' (Join-Path ${env:ProgramFiles(x86)} 'Microsoft\Edge\Application\msedge.exe')
if ([int](& $node -p "process.versions.node.split('.')[0]") -lt 22) {
    throw 'The browser check requires Node.js 22 or newer.'
}

# This script runs in its own PowerShell process. Discard inherited app, mail and database settings.
Get-ChildItem Env: | Where-Object { $_.Name -match '^(JOSPAT_|PG|DATABASE_URL$)' } |
    ForEach-Object { Remove-Item -LiteralPath ('Env:' + $_.Name) }

$postgresPort = Get-LoopbackPort
do { $previewPort = Get-LoopbackPort } while ($previewPort -eq $postgresPort)
$suffix = [Guid]::NewGuid().ToString('N')
$tempRoot = (Resolve-Path -LiteralPath ([IO.Path]::GetTempPath())).Path
$directory = Join-Path $tempRoot "jospat-check-$suffix"
$pgData = Join-Path $directory 'postgres'
$pgLog = Join-Path $directory 'postgres.log'
$passwordFile = Join-Path $directory 'password.txt'
$previewLog = Join-Path $directory 'preview.log'
$binary = Join-Path $directory 'jospat.exe'
$tempUser = 'jospat_' + $suffix
$tempPassword = [Guid]::NewGuid().ToString('N')

$env:DATABASE_URL = "postgres://${tempUser}:${tempPassword}@127.0.0.1:${postgresPort}/postgres?sslmode=disable"
$env:JOSPAT_TEST_DATABASE_URL = $env:DATABASE_URL
$env:JOSPAT_INSECURE_DEV = '1'
$env:JOSPAT_ANALYTICS_ENABLED = '1'
$env:JOSPAT_ADDR = "127.0.0.1:$previewPort"
$env:PGPASSWORD = $tempPassword

$preview = $null
$exitCode = 0
New-Item -ItemType Directory -Path $directory | Out-Null
Push-Location -LiteralPath $backend
try {
    Write-Host 'Starting a separate PostgreSQL cluster on loopback...'
    Set-Content -LiteralPath $passwordFile -Value $tempPassword -Encoding Ascii
    try {
        Invoke-Checked $initdb @('-D', $pgData, '-U', $tempUser, '--pwfile', $passwordFile,
            '-A', 'scram-sha-256', '--encoding=UTF8', '--no-locale') 'Temporary PostgreSQL setup'
    } finally {
        Remove-Item -LiteralPath $passwordFile -Force
    }
    Invoke-Checked $pgCtl @('-D', $pgData, '-l', $pgLog, '-o', "-h 127.0.0.1 -p $postgresPort",
        '-w', '-t', '20', 'start') 'Temporary PostgreSQL startup'
    $connectedUser = & $psql -X -qAt -w -h 127.0.0.1 -p $postgresPort -U $tempUser -d postgres -c 'SELECT current_user'
    if ($LASTEXITCODE -ne 0 -or $connectedUser -ne $tempUser) { throw 'Could not verify the temporary database connection.' }

    Write-Host 'Building JOSPAT and applying migrations...'
    Invoke-Checked $go @('build', '-o', $binary, '.') 'Go build'
    $env:JOSPAT_INSECURE_DEV = '0'
    $env:JOSPAT_ANALYTICS_ENABLED = '0'
    $env:JOSPAT_RESEND_API_KEY = 'local-startup-check'
    $env:JOSPAT_RESEND_FROM = 'preview-check@example.test'
    try {
        $preview = Start-Process -FilePath $binary -ArgumentList 'serve-migrate' -WorkingDirectory $backend -PassThru -WindowStyle Hidden `
            -RedirectStandardError $previewLog -RedirectStandardOutput (Join-Path $directory 'serve-out.log')
        $ready = $false
        for ($attempt = 0; $attempt -lt 40 -and -not $preview.HasExited; $attempt++) {
            try {
                $health = Invoke-RestMethod -Uri "http://127.0.0.1:$previewPort/healthz" -TimeoutSec 2
                if ($health.status -eq 'ok') { $ready = $true; break }
            } catch {
                Start-Sleep -Milliseconds 150
            }
        }
        if (-not $ready) { throw 'serve-migrate failed to start on the empty database.' }
        $usersTable = & $psql -X -qAt -w -h 127.0.0.1 -p $postgresPort -U $tempUser -d postgres -c "SELECT to_regclass('public.users')"
        if ($LASTEXITCODE -ne 0 -or $usersTable -ne 'users') { throw 'serve-migrate did not initialize PostgreSQL.' }
        Write-Host 'PASS: serve-migrate initialized the empty database and passed its health check.'
    } finally {
        if ($preview -and -not $preview.HasExited) {
            Stop-Process -Id $preview.Id -Force
            [void]$preview.WaitForExit(5000)
        }
        Remove-Item Env:JOSPAT_RESEND_API_KEY, Env:JOSPAT_RESEND_FROM
        $env:JOSPAT_INSECURE_DEV = '1'
        $env:JOSPAT_ANALYTICS_ENABLED = '1'
    }
    Invoke-Checked $binary @('migrate') 'Database migration'

    Write-Host 'Running Go tests and go vet...'
    Invoke-Checked $go @('test', '-count=1', '-v', './...') 'Go tests'
    Invoke-Checked $go @('vet', './...') 'Go vet'

    Write-Host 'Checking the landing page, workspace and moderator dashboard in Edge...'
    $preview = Start-Process -FilePath $binary -ArgumentList 'preview' -WorkingDirectory $backend -PassThru -WindowStyle Hidden `
        -RedirectStandardError $previewLog -RedirectStandardOutput (Join-Path $directory 'preview-out.log')
    Invoke-Checked $node @((Join-Path $PSScriptRoot 'check-preview.mjs'), $edge, $directory, $previewPort) 'Browser check'
} catch {
    $exitCode = 1
    [Console]::Error.WriteLine($_.Exception.Message)
    if (Test-Path -LiteralPath $previewLog) {
        Get-Content -LiteralPath $previewLog -Tail 15 |
            Where-Object { $_ -notmatch 'local auth code:' } | ForEach-Object { [Console]::Error.WriteLine($_) }
    }
} finally {
    Pop-Location
    try {
        if ($preview -and -not $preview.HasExited) {
            Stop-Process -Id $preview.Id -Force
            [void]$preview.WaitForExit(5000)
        }
        if (Test-Path -LiteralPath (Join-Path $pgData 'postmaster.pid')) {
            & $pgCtl -D $pgData -w -t 15 -m fast stop
            if ($LASTEXITCODE -ne 0 -and (Test-Path -LiteralPath (Join-Path $pgData 'postmaster.pid'))) {
                Invoke-Checked $pgCtl @('-D', $pgData, '-w', '-t', '15', '-m', 'immediate', 'stop') 'Temporary PostgreSQL shutdown'
            }
        }
        $resolved = (Resolve-Path -LiteralPath $directory).Path
        if ($resolved -ne $directory -or ((Get-Item -LiteralPath $resolved -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Unexpected temporary directory.'
        }
        if (Get-ChildItem -LiteralPath $resolved -Recurse -Force -Attributes ReparsePoint | Select-Object -First 1) {
            throw 'Unexpected link in the temporary directory.'
        }
        Remove-Item -LiteralPath $resolved -Recurse -Force
    } catch {
        $exitCode = 1
        [Console]::Error.WriteLine("Cleanup failed for $directory : $_")
    }
}

if ($exitCode -eq 0) { Write-Host 'PASS: Go and browser checks passed. Temporary database and files removed.' }
exit $exitCode
