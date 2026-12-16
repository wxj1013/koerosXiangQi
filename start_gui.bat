@echo off
cd /d "%~dp0"
title KoerosXiangQi
if not exist "koeros-xq.exe" (
    echo Building koeros-xq.exe...
    go build -o koeros-xq.exe ./cmd/koeros-xq
    if errorlevel 1 (
        echo Build failed. Make sure Go is installed and on PATH.
        pause
        exit /b 1
    )
)
echo.
echo Starting KoerosXiangQi Web GUI...
echo Open this URL if the browser does not open automatically:
echo   http://127.0.0.1:8765
echo.
echo Keep this window open while playing. Press Ctrl+C to stop.
echo.
koeros-xq.exe serve --addr 127.0.0.1:8765 --records records/games.jsonl --open
pause
