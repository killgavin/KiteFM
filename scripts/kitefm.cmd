@echo off
rem KiteFM cmd wrapper: keep beside kitefm-bin.exe; on exit, stay in the last browsed directory.
rem The binary is named kitefm-bin.exe so cmd does not run the exe instead of this wrapper (PATHEXT order).
set "KITEFM_TMP=%TEMP%\kitefm-cwd-%RANDOM%.txt"
"%~dp0kitefm-bin.exe" --cwd-file "%KITEFM_TMP%" %*
if not exist "%KITEFM_TMP%" goto :eof
set /p KITEFM_DIR=<"%KITEFM_TMP%"
del "%KITEFM_TMP%" >nul 2>&1
if defined KITEFM_DIR cd /d "%KITEFM_DIR%"
