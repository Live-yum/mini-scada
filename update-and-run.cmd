@echo off
setlocal
chcp 65001 >nul
set "PYTHONUTF8=1"
cd /d "%~dp0" || exit /b 1
python -u scripts\update_and_run.py
set "result=%errorlevel%"
if not defined SCADA_NO_PAUSE pause
exit /b %result%
