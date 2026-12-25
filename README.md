# KiteFM

個人用途的專案目錄跳轉工具：記錄已有專案與所在路徑，在命令列用最少步驟進到正確資料夾。單一執行檔、只用 Go 標準函式庫、平常不連網（手動 `kitefm upgrade` 時除外）。

> 2026-12-20 瘦身：預設體驗由檔案總管改為專案跳轉。舊版檔案總管試用期保留在 `kitefm --files`，確認不需要後再移除。

## 適用環境

- Windows：cmd、Windows PowerShell、pwsh、Windows Terminal
- Linux：本機 terminal，或 SSH 登入遠端主機後在遠端 shell 執行
- macOS：可編譯，次要支援

## 快速開始

先在專案資料夾登記一次，之後在任何目錄都能跳過去：

```text
cd E:\MyProjects\DreamStory
kitefm add                 # 登記目前資料夾，名稱預設用資料夾名
kitefm add DreamStory      # 或自己命名
kitefm browse             # 三欄畫面瀏覽（左登記/中樹/右目錄預覽）：樹游標停在目前資料夾，Tab 切左/中欄、Enter/g 跳轉、a 登記
kitefm add KiteFM E:\MyProjects\KiteFM

kitefm                     # 開三欄畫面，輸入關鍵字篩選專案，Enter 跳轉，Esc 取消
kitefm dream               # 唯一符合直接跳；多個符合開清單選
kitefm list                # 列出已登記專案
kitefm update DreamStory   # 專案搬家後，在新位置執行更新路徑
kitefm remove DreamStory   # 移除登記（不刪檔案）
kitefm check               # 檢查哪些登記路徑已不存在
kitefm upgrade             # 從 GitHub Release 更新到最新版（手動觸發才連網）
kitefm upgrade --check     # 只檢查有沒有新版，不下載
```

清單中最近用過的專案排前面；路徑不存在的專案會標示 `[不存在]`，按 Enter 不會跳轉。

三欄畫面：左欄登記專案、中欄樹狀圖（預設游標停在目前所在資料夾）、右欄目錄預覽。Tab 只在左欄與中欄之間切換；右欄不能移動過去選擇，單純顯示中欄游標資料夾的子資料夾，方便確認選到的是不是要的。中欄按 Enter 或 g 跳轉到游標資料夾，a 登記游標資料夾，→ 展開、← 收合、Backspace 上一層。視窗 60–99 欄時隱藏預覽（左＋樹），<60 欄只顯示焦點欄。

## 設定

專案登記存在使用者設定目錄的 `kitefm/projects.json`（Windows 為 `%AppData%\kitefm\projects.json`，Linux 為 `~/.config/kitefm/projects.json`），每筆只有名稱、路徑、最近使用時間，是可直接查看與備份的純文字 JSON。

- `--portable`：設定與 `projects.json` 放在執行檔旁
- `--config <path>` 或環境變數 `KITEFM_CONFIG`：指定設定檔，`projects.json` 放在同目錄

## 跳轉需要 wrapper

子程式不能直接改變父 shell 的目錄，請用 wrapper。未用 wrapper 直接執行時，跳轉會印出 `Set-Location -LiteralPath '...'` 指令供貼上執行。

- PowerShell／pwsh：把 `scripts/kitefm.ps1` 的內容加入 `$PROFILE`，並把 `$KiteFmExe` 改為執行檔路徑
- cmd：把執行檔改名為 `kitefm-bin.exe`，並將 `scripts/kitefm.cmd` 與它放同一目錄（同名時 cmd 會依 PATHEXT 先跑 exe，wrapper 不會被呼叫），之後打 `kitefm` 即走 wrapper
- bash／zsh：把 `scripts/kitefm.sh` 的內容加入 shell 設定

## 舊版檔案總管

`kitefm --files [目錄]` 開啟舊版檔案總管（常用／最近路徑、鍵盤瀏覽與檔案操作、回收區復原、搜尋與預覽、Q 熱鍵切換目錄），設定在同目錄的 `config.json`。隱藏資料夾預設顯示，按 `.` 切換；進到資料夾後按 Ctrl+D 加入常用路徑（最愛）。這是瘦身試用期的退路，預計確認專案跳轉夠用後移除。完整快捷鍵見程式內 `?` 或 [docs/specs/SPEC.md](docs/specs/SPEC.md)。

## 建置

需要 Go 1.22 以上，無第三方相依套件。程式碼在 `src/`，文件在 `docs/`（規格在 `docs/specs/`），wrapper 與建置腳本在 `scripts/`。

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

- 只用 Go 標準函式庫，不下載第三方元件；平常不連網、不蒐集遙測、無外掛。只有手動執行 `kitefm upgrade` 時才連 GitHub 下載 Release 資產，驗證 SHA-256 後替換執行檔，失敗退回舊版、退回也失敗時提示手動復原；不做啟動檢查、不全自動安裝，wrapper 不跟著更新。
- 專案登記只記錄路徑，不移動、不刪除任何檔案；`remove` 只移除登記。
- 詳細規格見 [docs/specs/SPEC.md](docs/specs/SPEC.md)。
