# KiteFM

個人用途的 command line 輕便檔案總管。版面接近 Windows 檔案總管，全部功能只用鍵盤操作；單一執行檔、只用 Go 標準函式庫、不連網。

## 適用環境

- Windows：cmd、Windows PowerShell、pwsh、Windows Terminal
- Linux：本機 terminal，或 SSH 登入遠端主機後在遠端 shell 執行
- macOS：可編譯，次要支援

SSH 使用時，執行檔與設定都放在遠端主機，瀏覽的是遠端檔案；client 電腦不需要安裝 KiteFM。

## 快速開始

```text
kitefm            # 從上次離開的目錄開啟
kitefm D:\Work    # 指定起始目錄
kitefm --help
kitefm --list .   # 非互動列出目錄
```

常用操作：方向鍵移動、Enter 開啟、Backspace 回上一層、Tab 切換左側導覽、Ctrl+D 加入常用路徑、`/` 篩選、`F` 遞迴搜尋、Space 多選、y/x/p 複製剪下貼上、`?` 說明、q 離開、Q 離開並切到游標所指目錄。完整快捷鍵見程式內 `?` 或 [docs/specs/SPEC.md](docs/specs/SPEC.md)。

## 設定

設定預設放在使用者設定目錄的 `kitefm/config.json`（Windows 為 `%AppData%\kitefm\config.json`，Linux 為 `~/.config/kitefm/config.json`），內容包含常用路徑、最近路徑、上次位置、排序與顯示偏好。

- `--portable`：設定放在執行檔旁的 `kitefm-config.json`
- `--config <path>` 或環境變數 `KITEFM_CONFIG`：指定設定檔
- Delete 移到設定目錄旁的 `trash` 回收區，`u` 可復原上次刪除，`T` 清空回收區

## 離開後停在瀏覽目錄

子程式不能直接改變父 shell 的目錄，請用 wrapper。用 wrapper 啟動後，`q` 離開會停在最後瀏覽的目錄；`Q` 則直接離開並切換到游標所指的目錄（右側資料夾本身、檔案的所在目錄，或左側常用／磁碟／最近路徑），不用先 Enter 進去再離開。若未用 wrapper 直接執行執行檔，按 `Q` 會在離開時印出 `Set-Location '...'` 指令供貼上執行。

- PowerShell／pwsh：把 `scripts/kitefm.ps1` 的內容加入 `$PROFILE`
- cmd：把執行檔改名為 `kitefm-bin.exe`，並將 `scripts/kitefm.cmd` 與它放同一目錄（同名時 cmd 會依 PATHEXT 先跑 exe，wrapper 不會被呼叫），之後打 `kitefm` 即走 wrapper
- bash／zsh：把 `scripts/kitefm.sh` 的內容加入 shell 設定

## 建置

需要 Go 1.22 以上，無第三方相依套件：

程式碼在 `src/`，文件在 `docs/`（規格在 `docs/specs/`），wrapper 與建置腳本在 `scripts/`。

```sh
cd src
go test ./...
go build -o ../kitefm .
# 交叉編譯
GOOS=windows GOARCH=amd64 go build -o ../dist/kitefm-windows-amd64.exe .
GOOS=linux   GOARCH=amd64 go build -o ../dist/kitefm-linux-amd64 .
GOOS=linux   GOARCH=arm64 go build -o ../dist/kitefm-linux-arm64 .
GOOS=darwin  GOARCH=arm64 go build -o ../dist/kitefm-darwin-arm64 .
```

或執行 `scripts/build.sh`／`scripts/build.ps1`。

## 設計與邊界

- 只用 Go 標準函式庫，不下載第三方元件；不連網、不蒐集遙測、不自動更新、無外掛。
- 刪除根目錄、家目錄與設定目錄會被拒絕；永久刪除需確認。
- 符號連結不跟隨遞迴；檔名中的終端控制字元會轉義顯示。
- 詳細規格見 [docs/specs/SPEC.md](docs/specs/SPEC.md)。
