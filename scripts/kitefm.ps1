# KiteFM PowerShell wrapper: on exit, stay in the last browsed directory.
# Add the function below to $PROFILE and set $KiteFmExe to the binary path.
$KiteFmExe = "$HOME\bin\kitefm-bin.exe"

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
