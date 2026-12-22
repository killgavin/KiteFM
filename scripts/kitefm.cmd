@echo off
rem KiteFM cmd wrapper: keep beside kitefm-bin.exe; on exit, stay in the last browsed directory.
rem The binary is named kitefm-bin.exe so cmd does not run the exe instead of this wrapper (PATHEXT order).
set "KITEFM_TMP=%TEMP%\kitefm-cwd-%RANDOM%.txt"
"%~dp0kitefm-bin.exe" --cwd-file "%KITEFM_TMP%" %*
if not exist "%KITEFM_TMP%" goto :eof
rem The binary writes the directory as UTF-8; switch the console code page
rem while reading and changing directory so non-ASCII paths survive on
rem e.g. Big5 (950) consoles, then restore the original code page.
set "KITEFM_CP="
for /f "tokens=2 delims=:." %%a in ('chcp') do set "KITEFM_CP=%%a"
chcp 65001 >nul
set /p KITEFM_DIR=<"%KITEFM_TMP%"
del "%KITEFM_TMP%" >nul 2>&1
if defined KITEFM_DIR cd /d "%KITEFM_DIR%"
if defined KITEFM_CP chcp %KITEFM_CP% >nul
