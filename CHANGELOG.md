# Changelog

## Unreleased

- 三欄版面調整（0.3.1-dev）：樹狀圖預設游標停在目前所在資料夾（`kitefm browse` 焦點改在樹欄）；右欄改為純顯示的目錄預覽區，不能移動過去選擇、無游標，只顯示樹游標資料夾的子資料夾供確認；Tab 只切左欄與中欄；中欄 Enter 改為直接跳轉（同 g），a 登記樹游標資料夾；移除右欄篩選與操作。窄視窗 60–99 欄左＋樹、<60 欄單欄。

## 0.3.0（2026-12-22）

- 三欄版面第二輪三方複審修正：清單刷新先重定位選取（a/g 不再默默改目標）、讀取失敗節點不隱性重試（明確展開才重試、樹游標與瀏覽路徑保持一致）、篩選編輯提示、長繁中登記名稱游標以顯示格數開窗、過期訊息清除與空清單狀態區分、Windows 磁碟機大小寫定位。

- 新增簡易資料夾瀏覽：專案清單按 Tab 或 kitefm browse 開啟，只列資料夾（含隱藏），Enter 進入、Backspace 上一層、/ 篩選、a 登記為專案、g 直接跳轉；Windows 根目錄往上列磁碟機。不需記長路徑即可登記。
- 第三輪三方複審修正：登記路徑入庫前擋非絕對路徑（工作目錄被刪時不寫出讀不回來的登記檔）、Windows 測試 fixture 明確 skip。
- 第二輪三方複審修正：檔案鎖取消 stale 自動接管（逾時提示手動清除）、upgrade 在位版本確認失敗即中止、專案路徑解析不 TrimSpace、paste 逾時不被 ticker 提前解除、last_used 寫入失敗不阻擋跳轉、PowerShell 空 cwd 檔防護。
- 第一輪三方複審（ChatGPT／Gemini）修正：projects.json 跨程序鎖與選定後重讀確認（防多終端機舊快照覆寫）、讀寫大小上限一致、路徑不 TrimSpace 且拒絕相對路徑；upgrade 跨程序互斥、唯一備份與回復錯誤明列、redirect 逐跳白名單、解壓 limit+1、Windows 暫存檔帶 .exe；PowerShell wrapper UTF-8 讀取與 -LiteralPath、cmd 暫時切換 code page 65001；不完整 bracketed paste 逾時復原；文件揭露 show_hidden 一次性重置。
- 新增手動更新 `kitefm upgrade [--check]`：查 GitHub 最新 Release，驗證 SHA-256 後替換執行檔，失敗退回舊版，開發版不降版；平常不連網、不自動檢查，wrapper 不跟著更新。
- 舊版檔案總管（`--files`）改為預設顯示隱藏資料夾，`.` 仍可切換；舊設定檔的 `show_hidden=false` 視為舊預設，載入時一次性遷移為顯示，之後使用者的切換選擇照常保存。
- 功能瘦身（0.3.0-dev）：預設改為專案目錄跳轉。`kitefm` 開專案清單篩選、`kitefm <關鍵字>` 唯一符合直接跳，`add/list/update/remove/check` 管理登記，資料存獨立 `projects.json`（名稱、路徑、最近使用時間）。舊版檔案總管退到 `kitefm --files`，試用期保留、確認不需要後移除。
- `scripts/kitefm.cmd` 移除括號區塊，避免 `%KITEFM_DIR%` 在 `set /p` 執行前就被展開成空值、造成 `cd` 語法錯誤。
- `scripts/kitefm.cmd`／`kitefm.ps1` 註解改純 ASCII、`.cmd` 改 CRLF 換行並加 `.gitattributes` 固定，避免 cmd 以 Big5 解析 UTF-8 中文註解造成亂碼與批次解析錯誤。
- cmd wrapper 改呼叫 `kitefm-bin.exe`，避免與 `kitefm.cmd` 同名時 cmd 依 PATHEXT 先跑 exe、wrapper 不被呼叫，`Q` 熱鍵在 cmd 也能自動切換目錄。
- Repo 結構整理：程式碼移入 `src/`、規格移入 `docs/specs/`，建置腳本與 README 路徑同步更新；功能不變。

## 0.2.0

- 新增 `Q` 熱鍵：離開並讓 shell wrapper 直接切換到游標所指的目錄（資料夾本身、檔案所在目錄、左側常用／磁碟／最近路徑、常用路徑清單游標），把關閉與 Set-Location 合併成一步；未用 wrapper 時離開印出 Set-Location 指令。

## 0.1.0

- 第一版：Explorer 式版面（左側常用路徑／磁碟／最近路徑、右側詳細清單）。
- 鍵盤瀏覽、前進後退、路徑輸入與 Tab 補全、篩選、遞迴搜尋、排序、隱藏檔切換、文字預覽。
- 常用路徑新增／改名／移除／排序與數字鍵跳轉；最近路徑與上次位置記錄。
- 多選、複製／剪下／貼上、複製到／移動到、改名、新增檔案／資料夾。
- 刪除到 KiteFM 回收區與復原、永久刪除確認、清空回收區。
- 衝突處理（覆寫／略過／自動改名）、操作進度與 Esc 取消。
- 編輯器整合、目前目錄 shell 指令、離開後停在瀏覽目錄的 shell wrapper。
- 只用 Go 標準函式庫；Windows／Linux／macOS 交叉編譯。
