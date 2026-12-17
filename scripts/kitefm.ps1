# KiteFM PowerShell wrapper：離開後停在最後瀏覽的目錄。
# 把下面函式加入 $PROFILE，並把 $KiteFmExe 改成執行檔路徑。
$KiteFmExe = "$HOME\bin\kitefm.exe"

function kitefm {
    $tmp = [System.IO.Path]::GetTempFileName()
    try {
        & $KiteFmExe --cwd-file $tmp @args
        if (Test-Path $tmp) {
            $dir = (Get-Content $tmp -Raw).Trim()
            if ($dir -and (Test-Path $dir)) { Set-Location $dir }
        }
    } finally {
        Remove-Item $tmp -ErrorAction SilentlyContinue
    }
}
