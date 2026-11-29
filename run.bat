@echo off
rem Photo Gallery launcher: builds the server if Go is installed, then starts it.
rem Keep this file ASCII-only with CRLF line endings: cmd.exe misreads it otherwise.
rem The exe is always called by full path: some PCs do not run programs from the current folder.
set "HERE=%~dp0"
set "EXE=%HERE%photo-gallery.exe"
cd /d "%HERE%"

where go >nul 2>nul
if not errorlevel 1 (
  echo Building photo-gallery.exe ...
  go build -o "%EXE%" .
  if errorlevel 1 (
    echo.
    echo Build failed. See the messages above.
    pause
    exit /b 1
  )
)

if not exist "%EXE%" (
  echo photo-gallery.exe not found and Go is not installed.
  echo Install Go from https://go.dev/dl/ or copy photo-gallery.exe into this folder.
  pause
  exit /b 1
)

"%EXE%" %*
echo.
echo Server stopped.
pause
