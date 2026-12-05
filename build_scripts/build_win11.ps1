$ErrorActionPreference = "Stop"

$RootDir = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
Set-Location $RootDir

Write-Host "==> Building TubeRelay (影流轉) for Windows 11..."
pyinstaller `
  --noconfirm `
  --clean `
  --windowed `
  --onedir `
  --name "TubeRelay" `
  --icon "assets/icon.ico" `
  --add-data "assets/icon.png;assets" `
  --paths "src" `
  --collect-submodules "yt_dlp" `
  --collect-submodules "playwright" `
  --collect-data "playwright" `
  --collect-data "googleapiclient" `
  "src/media_transfer/app.py"

Write-Host "==> Done! Output folder: $RootDir\dist\TubeRelay\TubeRelay.exe"
