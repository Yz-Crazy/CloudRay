@echo off
setlocal EnableExtensions DisableDelayedExpansion
pushd "%~dp0..\.." || exit /b 1

where gcc.exe >nul 2>&1
if errorlevel 1 if exist "C:\msys64\ucrt64\bin\gcc.exe" set "PATH=C:\msys64\ucrt64\bin;%PATH%"
for %%T in (go.exe gcc.exe windres.exe) do (
    where %%T >nul 2>&1 || (
        echo Missing %%T. Check Go and MSYS2 UCRT64 in PATH. 1>&2
        goto failed
    )
)

set "GOOS=windows"
set "GOARCH=amd64"
set "CGO_ENABLED=1"
set "CC=gcc"
set "output=dist\CloudRay-dev-windows-amd64.exe"
set "resource=icon_windows_amd64.syso"
set "built="
set "rc=dist\CloudRay-%RANDOM%-%RANDOM%.rc"
if not exist dist\ (
    mkdir dist || goto failed
)

if not exist "assets\icon.ico" (
    echo Missing assets\icon.ico. Extract the complete CloudRay source archive. 1>&2
    goto failed
)
if exist "%resource%" (
    echo Cannot overwrite existing %resource%. 1>&2
    goto failed
)
if exist "%rc%" goto failed
echo [1/2] Compiling the Windows icon with windres...
>"%rc%" echo 1 ICON "assets/icon.ico"
if errorlevel 1 goto cleanup
windres -i "%rc%" -J rc -I . -O coff -o "%resource%"
if errorlevel 1 goto cleanup
echo [2/2] Building CloudRay with Go...
go build -trimpath -ldflags="-H=windowsgui" -o "%output%" .
if errorlevel 1 goto cleanup
set "built=1"

:cleanup
if exist "%rc%" del /q "%rc%"
if exist "%resource%" del /q "%resource%"
if not defined built goto failed
echo Built "%CD%\%output%"
popd
exit /b 0

:failed
popd
if not defined CI pause
exit /b 1

rem 文件职责：构建带图标、无控制台窗口的 Windows x64 版 CloudRay。
rem 中文说明放在所有退出语句之后，避免不同代码页影响 CMD 逐行读取命令。
rem 优先使用 PATH 中的编译器，找不到时再检查 MSYS2 默认安装目录。
rem LLVM 版 windres 需要明确的输入文件名，因此先写临时资源脚本，不用管道。
rem Go 自动链接根目录中的平台资源，遇到已有同名文件时停止，避免误删。
rem 编译失败时清理本次资源，在本地暂停以便双击运行的用户查看错误。
