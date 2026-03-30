param(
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
$publicInfo = Join-Path $root "public-url.txt"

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

foreach ($path in @($appOut, $appErr, $tunnelOut, $tunnelErr, $publicInfo)) {
  if (Test-Path $path) {
    Remove-Item -LiteralPath $path -Force
  }
}

$serverCommand = @(
  '$env:APP_PASSWORD="' + $Password + '"',
  '$env:PORT="' + $Port + '"'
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
  -ArgumentList "tunnel", "--url", ("http://127.0.0.1:" + $Port), "--metrics", "127.0.0.1:45678" `
  -WorkingDirectory $root `
  -RedirectStandardOutput $tunnelOut `
  -RedirectStandardError $tunnelErr `
  -PassThru

$publicUrl = $null
for ($i = 0; $i -lt 30; $i++) {
  Start-Sleep -Seconds 1
  $logs = @()
  if (Test-Path $tunnelErr) {
    $logs += Get-Content -LiteralPath $tunnelErr -ErrorAction SilentlyContinue
  }
  if (Test-Path $tunnelOut) {
    $logs += Get-Content -LiteralPath $tunnelOut -ErrorAction SilentlyContinue
  }

  foreach ($line in $logs) {
    if ($line -match "https://[a-zA-Z0-9.-]+trycloudflare.com") {
      $publicUrl = $matches[0]
      break
    }
  }

  if ($publicUrl) {
    break
  }
}

if (-not $publicUrl) {
  throw "Failed to get public URL. Check cloudflared.err.log"
}

@(
  "Public URL: $publicUrl"
  "Password: $Password"
  "Port: $Port"
  "Server PID: $($serverProcess.Id)"
  "Tunnel PID: $($tunnelProcess.Id)"
) | Set-Content -LiteralPath $publicInfo -Encoding UTF8

Write-Host ""
Write-Host "Site published."
Write-Host "URL: $publicUrl"
Write-Host "Password: $Password"
Write-Host ""
Write-Host "Details saved to $publicInfo"
