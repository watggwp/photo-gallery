@echo off
chcp 65001 >nul
cd /d "%~dp0"
where go >nul 2>nul && go build -o photo-gallery.exe .
if not exist photo-gallery.exe (
  echo ไม่พบ photo-gallery.exe และไม่พบ Go สำหรับ build
  pause
  exit /b 1
)
photo-gallery.exe %*
pause
