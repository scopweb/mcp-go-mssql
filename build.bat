@echo off
REM ============================================
REM  Build script for mcp-go-mssql
REM  Compiles into the build\ folder
REM ============================================

setlocal enabledelayedexpansion

echo.
echo ============================================
echo   mcp-go-mssql - Build Script
echo ============================================
echo.

REM Check if Go is available
go version >nul 2>&1
if %errorlevel% neq 0 (
    echo [ERROR] Go is not installed or not in PATH
    echo Please install Go from https://golang.org/dl/
    pause
    exit /b 1
)

REM Create build directory if it doesn't exist
if not exist build (
    echo [INFO] Creating build directory...
    mkdir build
)

REM Clean previous builds (including old names)
echo [INFO] Cleaning previous builds...
if exist build\mcp-go-mssql-dev.exe     del /f /q build\mcp-go-mssql-dev.exe
if exist build\mcp-go-mssql-secure.exe  del /f /q build\mcp-go-mssql-secure.exe
if exist build\mcp-go-mssql.exe         del /f /q build\mcp-go-mssql.exe

REM Tidy modules
echo [1/4] Running go mod tidy...
go mod tidy
if %errorlevel% neq 0 (
    echo [ERROR] go mod tidy failed
    pause
    exit /b 1
)

REM Build development version (with debug symbols)
echo [2/4] Building development version...
go build -o build\mcp-go-mssql-dev.exe ./cmd/mcp-go-mssql
if %errorlevel% neq 0 (
    echo [ERROR] Development build failed
    pause
    exit /b 1
)

REM Normal production binary used by MCP configs. Stripped; no dev symbols.
echo [3/4] Building production version...
go build -ldflags "-w -s" -o build\mcp-go-mssql.exe ./cmd/mcp-go-mssql
if %errorlevel% neq 0 (
    echo [ERROR] Production build failed
    pause
    exit /b 1
)

echo [4/4] Copying production version to mcp-go-mssql-secure.exe...
copy /y build\mcp-go-mssql.exe build\mcp-go-mssql-secure.exe >nul
if %errorlevel% neq 0 (
    echo [ERROR] Failed to copy production executable
    pause
    exit /b 1
)

echo.
echo ============================================
echo   BUILD SUCCESSFUL
echo ============================================
echo.
echo   Development: build\mcp-go-mssql-dev.exe
echo   Production:  build\mcp-go-mssql.exe
echo   Alias:       build\mcp-go-mssql-secure.exe
echo.

dir /b build\mcp-go-mssql*.exe
echo.

echo Usage:
echo   Development (with symbols):  build\mcp-go-mssql-dev.exe
echo   Production (recommended):    build\mcp-go-mssql.exe
echo.

pause
