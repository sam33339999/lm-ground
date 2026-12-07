# lm-ground

區網內自架的 LLM 測試環境：多人帳號、多個 OpenAI 相容端點、多模型並排比較、對話可共用與複製。
整個服務是一個執行檔（Go 後端 + 內嵌的 React 前端），資料存在 SQLite。

## 建置與執行

需要 Go 1.24+、Node、pnpm。

```bash
make build            # 先 build web/dist，再編進單一執行檔 ./lm-ground
./lm-ground           # 預設 :8600，資料放在 ./data
```

| 參數 | 環境變數 | 預設 | 說明 |
|---|---|---|---|
| `-addr` | `LMG_ADDR` | `:8600` | 監聽位址 |
| `-data` | `LMG_DATA` | `./data` | 資料目錄（`lm-ground.db` 與 `images/`） |

設定也可以寫在工作目錄的 `.env`（範本見 `.env.example`），已存在的環境變數優先。

| 環境變數 | 預設 | 說明 |
|---|---|---|
| `LMG_REQUEST_LOG` | 關閉 | 設為 `true` 後記錄每次送往 LLM server 的 request body 與原始 response，只有管理員能在「請求紀錄」頁檢視。**管理員會因此讀得到所有人的對話內容**，啟用時所有使用者都會看到告知。 |
| `LMG_REQUEST_LOG_DAYS` | `30` | 請求紀錄保留天數，`0` 為永久保留 |

第一個註冊的帳號會成為管理員。備份只要複製資料目錄。

也可以用 Docker：`docker compose up -d --build`。

## 開發

```bash
make dev-server       # Go API，127.0.0.1:8600
make dev-web          # Vite dev server，http://localhost:5173，/api 會代理到 Go
```

## 結構

- `main.go`：啟動與參數
- `internal/server/`：HTTP API（帳號、端點、對話、串流轉發、圖片）
- `web/`：React + Vite + Tailwind 前端，`web/embed.go` 把 `web/dist` 內嵌進執行檔
  - `web/src/components/ui/`：shadcn/ui 官方元件（`pnpm dlx shadcn@latest add <name>` 新增）
  - `web/src/components/ai-elements/`：來自 AI Elements registry 的元件（思考過程、模型選擇器）
  - 圖示一律使用 `lucide-react`
