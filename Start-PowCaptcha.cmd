@echo off
setlocal
chcp 65001 >nul
pushd "%~dp0"
if not exist "bin\powcaptcha.exe" (
  echo Build first: npm ci ^&^& npm run bundle
  pause
  popd
  exit /b 1
)
echo.
echo  PowCaptcha    http://127.0.0.1:8787/
echo  Console       http://127.0.0.1:8787/admin
echo  Press Ctrl+C to stop.
echo.
"bin\powcaptcha.exe" -data "data" -setup-file
if errorlevel 1 pause
popd
endlocal
