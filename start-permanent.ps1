param(
  [Parameter(Mandatory = $true)]
  [string]$TunnelToken,

  [Parameter(Mandatory = $true)]
  [string]$PublicBaseUrl,

  [string]$Port = "8080",
  [string]$Password = "",
  [string]$UploadDir = ""
)

$ErrorActionPreference = "Stop"

$root = Split-Path -Parent $MyInvocation.MyCommand.Path
$appOut = Join-Path $root "server.out.log"
$appErr = Join-Path $root "server.err.log"
$tunnelOut = Join-Path $root "cloudflared.out.log"
$tunnelErr = Join-Path $root "cloudflared.err.log"
$runInfo = Join-Path $root "permanent-run-info.txt"

function New-RandomPassword {
  $alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
  -join (1..18 | ForEach-Object { $alphabet[(Get-Random -Minimum 0 -Maximum $alphabet.Length)] })
}

function Stop-PortProcess {
  param([string]$TargetPort)

  $connections = netstat -ano | Select-String ":$TargetPort"
  foreach ($connection in $connections) {
    $parts = ($connection.ToString() -split "\s+") | Where-Object { $_ }
    if ($parts.Length -ge 5) {
      $pid = $parts[-1]
      if ($pid -match "^\d+$") {
        try {
          Stop-Process -Id ([int]$pid) -Force -ErrorAction Stop
        } catch {
        }
      }
    }
  }
}

if ([string]::IsNullOrWhiteSpace($Password)) {
  $Password = New-RandomPassword
}

Stop-PortProcess -TargetPort $Port

foreach ($path in @($appOut, $appErr, $tunnelOut, $tunnelErr, $runInfo)) {
  if (Test-Path $path) {
    Remove-Item -LiteralPath $path -Force
  }
}

$serverCommand = @(
  '$env:APP_PASSWORD="' + $Password + '"',
  '$env:PORT="' + $Port + '"',
  '$env:PUBLIC_BASE_URL="' + $PublicBaseUrl + '"'
)

if (-not [string]::IsNullOrWhiteSpace($UploadDir)) {
  $serverCommand += '$env:CLOUD_UPLOAD_DIR="' + $UploadDir + '"'
}

$serverCommand += 'go run .'
$serverProcess = Start-Process `
  -FilePath "powershell.exe" `
  -ArgumentList "-NoProfile", "-Command", ($serverCommand -join "; ") `
  -WorkingDirectory $root `
  -RedirectStandardOutput $appOut `
  -RedirectStandardError $appErr `
  -PassThru

Start-Sleep -Seconds 4

$health = $null
try {
  $health = Invoke-WebRequest -UseBasicParsing -Uri ("http://127.0.0.1:" + $Port + "/healthz") -TimeoutSec 8
} catch {
  $health = $null
}

if ($null -eq $health -or $health.StatusCode -ne 200) {
  throw "Local server did not start. Check server.err.log"
}

$tunnelProcess = Start-Process `
  -FilePath "cloudflared.exe" `
  -ArgumentList "tunnel", "run", "--token", $TunnelToken `
  -WorkingDirectory $root `
  -RedirectStandardOutput $tunnelOut `
  -RedirectStandardError $tunnelErr `
  -PassThru

Start-Sleep -Seconds 5

if ($tunnelProcess.HasExited) {
  throw "cloudflared exited early. Check cloudflared.err.log"
}

@(
  "Public URL: $PublicBaseUrl"
  "Password: $Password"
  "Port: $Port"
  "Server PID: $($serverProcess.Id)"
  "Tunnel PID: $($tunnelProcess.Id)"
) | Set-Content -LiteralPath $runInfo -Encoding UTF8

Write-Host ""
Write-Host "Permanent tunnel started."
Write-Host "URL: $PublicBaseUrl"
Write-Host "Password: $Password"
Write-Host ""
Write-Host "Details saved to $runInfo"
