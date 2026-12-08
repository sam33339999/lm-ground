<p align="center">
  <img src="web/public/favicon.svg" width="96" height="96" alt="lm-ground">
</p>

<h1 align="center">lm-ground</h1>

<p align="center">
  <a href="README.md">English</a> · 繁體中文 · <a href="README_zh-cn.md">简体中文</a>
</p>

區網內自架的 LLM 測試環境：多人帳號、多個 OpenAI 相容端點、多模型並排比較。
整個服務是一個執行檔（Go 後端 + 內嵌的 React 前端），資料存在 SQLite。

## 功能

- **多端點、多模型並排**：同一則提問同時送給多個模型，並排比較回答與速度。
- **多人使用**：帳號與管理員，端點、人設、工具、提示詞都可以選擇是否共用；對話可共用與複製。
- **在後端產生回答**：關掉分頁後回答仍會繼續產生，回來時自動接回；側邊欄會標示正在產生的對話。
- **工具呼叫**：網路搜尋（DeepSeek Search API 或 SearXNG），回答附上來源。
- **人設（soul）**：可重複使用的 system prompt，開始對話時選用。
- **提示詞庫**：收藏提示詞，並保存不同模型對同一提示詞的回答。
- **排程**：像 crontab 一樣，在指定時間把固定的提示詞送給選定的模型；可以用文字描述時間，由模型轉成 cron，儲存前會顯示接下來的執行時間供確認。每次執行都是一個新對話。
- **內容呈現**：Markdown、程式碼上色與複製、數學式、Mermaid 圖表、HTML 預覽（沙箱 iframe）、圖片上傳。
- **對話管理**：搜尋、固定、封存、自動命名、匯出 Markdown、複製整個對話。
- **速度統計**：各模型的首字時間與產生速度。
- **API key 加密儲存**：以 AES-256-GCM 加密，介面上只顯示頭尾幾碼。
- **分層設定**：內建預設 < 站台預設 < 個人設定。

## 快速開始

需要 Go 1.27+、Node、pnpm。

```bash
make build            # 先 build web/dist，再編進單一執行檔 ./lm-ground
./lm-ground generate  # 產生 .env（可省略，全部都有預設值）
./lm-ground serve     # 預設 :8600，資料放在 ./data
```

打開 `http://localhost:8600`，第一個註冊的帳號會成為管理員。

也可以用 Docker：

```bash
docker compose up -d --build
```

## 指令

不帶指令直接執行 `lm-ground` 等同 `lm-ground serve`。每個指令都接受 `--env` 與 `--data`。

| 指令 | 說明 |
|---|---|
| `lm-ground serve [--addr ADDR]` | 啟動服務 |
| `lm-ground generate [--force]` | 產生附註解的 env 檔，並填入隨機的 `LMG_SECRET_KEY` |
| `lm-ground user list` | 列出帳號 |
| `lm-ground user reset-password NAME [--password-stdin]` | 重設密碼並登出該使用者；預設印出隨機新密碼 |
| `lm-ground user promote NAME` / `demote NAME` | 設為或取消管理員（不能取消最後一位管理員） |
| `lm-ground backup [FILE] [--no-key]` | 把資料庫、圖片與 `secret.key` 打包成 `.tar.gz`，服務執行中也可以跑 |
| `lm-ground doctor [--offline]` | 檢查設定、資料庫、已存的 API key 能否解密、端點連線 |
| `lm-ground rekey --generate\|--stdin\|--file [--force]` | 更換加密金鑰並重新加密已存的 API key（需先停止服務） |
| `lm-ground health` | 服務的 `/healthz` 有回應時 exit 0（給容器健康檢查用） |
| `lm-ground version` / `help` | 版本與說明 |

### 環境（`--env`）

```bash
lm-ground generate --env prod   # 產生 .env.prod
lm-ground serve --env prod      # 使用 .env.prod
lm-ground serve --env /etc/lm-ground/env   # 也可以給檔案路徑
```

- 不指定時讀取工作目錄的 `.env`，沒有也可以。指定的環境檔不存在則會報錯。
- 優先順序：命令列參數 > 已存在的環境變數 > env 檔。
- `generate` 不會覆蓋既有檔案（加 `--force` 才會）。資料目錄已經有資料時不會填入 `LMG_SECRET_KEY`，
  避免已儲存的 API key 無法解密。

### 備份與還原

```bash
lm-ground backup                          # 產生 lm-ground-backup-<時間>.tar.gz
mkdir data && tar -xzf 備份.tar.gz -C data  # 還原：解到空的資料目錄
```

`backup` 用 `VACUUM INTO` 取得一致的資料庫快照。壓縮檔內含 `secret.key`（可用 `--no-key` 排除），請當成機密保管。
如果用的是 `LMG_SECRET_KEY`，金鑰不在壓縮檔內，要另外保存。

### 更換加密金鑰

```bash
lm-ground rekey --generate   # 產生新的 LMG_SECRET_KEY 並印出
lm-ground rekey --stdin      # 從標準輸入讀取自訂的 LMG_SECRET_KEY
lm-ground rekey --file       # 改回使用資料目錄內的 secret.key
```

先停止服務再執行，完成後依提示更新 env 檔再啟動。只要有任何一筆 API key 無法用目前的金鑰解開，就不會做任何變更。

## 設定

| 參數 | 環境變數 | 預設 | 說明 |
|---|---|---|---|
| `--env` | | `.env` | 環境名稱（`prod` → `.env.prod`）或 env 檔路徑 |
| `--addr` | `LMG_ADDR` | `:8600` | 監聽位址 |
| `--data` | `LMG_DATA` | `./data` | 資料目錄（`lm-ground.db`、`images/`、`secret.key`） |
| | `LMG_SECRET_KEY` | 未設定 | API key 的加密金鑰。未設定時使用資料目錄內的 `secret.key`。直接更改會讓已儲存的 API key 無法解密，請用 `lm-ground rekey` |
| | `LMG_REQUEST_LOG` | 關閉 | 設為 `true` 後記錄每次送往 LLM server 的 request body 與原始 response，只有管理員能在「請求紀錄」頁檢視。**管理員會因此讀得到所有人的對話內容**，啟用時所有使用者都會看到告知 |
| | `LMG_REQUEST_LOG_DAYS` | `30` | 請求紀錄保留天數，`0` 為永久保留 |

`GET /healthz` 不需登入，資料庫可用時回 200。Docker 映像已設定 `HEALTHCHECK`。

## 開發

```bash
make dev-server       # Go API，127.0.0.1:8600
make dev-web          # Vite dev server，http://localhost:5173，/api 會代理到 Go
go test ./...
```

## 結構

- `main.go`、`cli.go`、`admin_cli.go`：指令與參數
- `internal/server/`：HTTP API（帳號、端點、對話、產生回答、工具、提示詞庫、排程、圖片）與維護功能
- `web/`：React + Vite + Tailwind 前端，`web/embed.go` 把 `web/dist` 內嵌進執行檔
  - `web/src/components/ui/`：shadcn/ui 元件（`pnpm dlx shadcn@latest add <name>` 新增）
  - `web/src/components/ai-elements/`：來自 AI Elements registry 的元件
  - `web/src/components/logo.tsx`、`web/public/favicon.svg`：標誌
  - 圖示一律使用 `lucide-react`
