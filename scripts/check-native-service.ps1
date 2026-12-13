# Read-only checks of critical defaults; not a substitute for service-manager testing.
$ErrorActionPreference = 'Stop'
$projectDir = Split-Path -Parent $PSScriptRoot
$unitPath = Join-Path $projectDir 'deploy/systemd/mini-scada.service'
$xmlPath = Join-Path $projectDir 'deploy/windows/mini-scada-service.xml'
$unit = Get-Content -Raw -LiteralPath $unitPath
$config = [xml](Get-Content -Raw -LiteralPath $xmlPath)
function Require-Match([string]$Text, [string]$Pattern, [string]$Message) {
    if ($Text -notmatch $Pattern) { throw $Message }
}
Require-Match $unit '(?m)^User=mini-scada\s*$' 'systemd service account missing'
Require-Match $unit '(?m)^Environment=MINISCADA_LISTEN=127\.0\.0\.1:8080\s*$' 'systemd loopback default missing'
Require-Match $unit '(?m)^Environment=MINISCADA_DATA=/var/lib/mini-scada\s*$' 'systemd data directory missing'
Require-Match $unit '(?m)^ExecStart=/opt/mini-scada/mini-scada\s*$' 'systemd executable missing'
Require-Match $unit '(?m)^TimeoutStopSec=60s\s*$' 'systemd stop timeout missing'
Require-Match $unit '(?m)^NoNewPrivileges=true\s*$' 'systemd privilege restriction missing'
Require-Match $unit '(?m)^PrivateDevices=true\s*$' 'systemd default device isolation missing'
if ($unit -match '(?m)^Environment=MINISCADA_(MASTER_KEY|IOTDB_PASSWORD)=') { throw 'systemd example must not contain credentials' }
$service = $config.service
if ($service.id -ne 'MiniSCADA' -or $service.executable -ne '%BASE%\mini-scada.exe') { throw 'WinSW service or executable mismatch' }
if ($service.serviceaccount.domain -ne 'NT AUTHORITY' -or $service.serviceaccount.user -ne 'LocalService') { throw 'WinSW service must use the documented restricted account' }
if ($service.stoptimeout -ne '60 sec' -or $service.stopparentprocessfirst -ne 'true') { throw 'WinSW stop configuration mismatch' }
if ($service.envFile -ne 'C:\ProgramData\MiniSCADA\config\service.env') { throw 'WinSW external environment file mismatch' }
$listener = @($service.env | Where-Object { $_.name -eq 'MINISCADA_LISTEN' })
$dataDir = @($service.env | Where-Object { $_.name -eq 'MINISCADA_DATA' })
if ($listener.Count -ne 1 -or $listener[0].value -ne '127.0.0.1:8080') { throw 'WinSW loopback default missing' }
if ($dataDir.Count -ne 1 -or $dataDir[0].value -ne 'C:\ProgramData\MiniSCADA\data') { throw 'WinSW data directory mismatch' }
if (@($service.env | Where-Object { $_.name -in @('MINISCADA_MASTER_KEY', 'MINISCADA_IOTDB_PASSWORD') }).Count -ne 0) { throw 'WinSW example must not contain credentials' }
if ($null -ne $service.download -or $null -ne $service.stoparguments -or $null -ne $service.stopexecutable) { throw 'WinSW example must not download or override the stop mechanism' }
if ($service.log.mode -ne 'roll-by-size' -or $service.log.keepFiles -ne '8') { throw 'WinSW log rotation mismatch' }
Write-Output 'Native service examples passed static checks; actual installation and stop behavior are unverified.'
