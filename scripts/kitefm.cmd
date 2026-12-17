@echo off
rem KiteFM cmd wrapper：與 kitefm.exe 放同一目錄，離開後停在最後瀏覽的目錄。
set "KITEFM_TMP=%TEMP%\kitefm-cwd-%RANDOM%.txt"
"%~dp0kitefm.exe" --cwd-file "%KITEFM_TMP%" %*
if exist "%KITEFM_TMP%" (
  set /p KITEFM_DIR=<"%KITEFM_TMP%"
  del "%KITEFM_TMP%" >nul 2>&1
  if defined KITEFM_DIR cd /d "%KITEFM_DIR%"
)
