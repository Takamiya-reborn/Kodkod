# 构建脚本：带 Wails 生产标签编译，并直接覆盖 kodkod.exe。
$ErrorActionPreference = 'Stop'

go build -tags desktop,production -ldflags=-H=windowsgui -o kodkod.new.exe .
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

# 运行中的 exe 被 Windows 锁定，无法删除/覆盖（只能重命名）。
# 先结束运行中的程序再替换，避免留下 kodkod.exe~ 改名备份。
taskkill /F /IM kodkod.exe 2>$null | Out-Null
Start-Sleep -Milliseconds 500

Remove-Item kodkod.exe -Force
Move-Item -Force kodkod.new.exe kodkod.exe

# 清理历史遗留的改名备份
Remove-Item kodkod.exe~ -ErrorAction SilentlyContinue
