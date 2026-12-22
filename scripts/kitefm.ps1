# KiteFM PowerShell wrapper: on exit, stay in the last browsed directory.
# Add the function below to $PROFILE and set $KiteFmExe to the binary path.
$KiteFmExe = "$HOME\bin\kitefm-bin.exe"

function kitefm {
    $tmp = [System.IO.Path]::GetTempFileName()
    try {
        & $KiteFmExe --cwd-file $tmp @args
        if (Test-Path -LiteralPath $tmp) {
            # The binary writes UTF-8 without BOM; Windows PowerShell 5.1
            # would otherwise decode it with the ANSI code page and garble
            # non-ASCII paths. Trim only the line ending, never spaces
            # (a trailing space can be part of the directory name).
            $raw = Get-Content -LiteralPath $tmp -Raw -Encoding UTF8
            $dir = if ($raw) { $raw.TrimEnd("`r", "`n") } else { $null }
            if ($dir -and (Test-Path -LiteralPath $dir)) { Set-Location -LiteralPath $dir }
        }
    } finally {
        Remove-Item -LiteralPath $tmp -ErrorAction SilentlyContinue
    }
}
