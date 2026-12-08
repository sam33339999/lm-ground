<p align="center">
  <img src="web/public/favicon.svg" width="96" height="96" alt="lm-ground">
</p>

<h1 align="center">lm-ground</h1>

<p align="center">
  <a href="README.md">English</a> · <a href="README_zh-tw.md">繁體中文</a> · 简体中文
</p>

局域网内自托管的 LLM 测试环境：多用户账号、多个 OpenAI 兼容端点、多模型并排对比。
整个服务是一个可执行文件（Go 后端 + 内嵌的 React 前端），数据存放在 SQLite。

> 目前界面文字为繁体中文。

## 功能

- **多端点、多模型并排**：同一个问题同时发给多个模型，并排对比回答与速度。
- **多用户**：账号与管理员，端点、人设、工具、提示词都可以选择是否共享；对话可共享与复制。
- **在后端生成回答**：关闭标签页后回答仍会继续生成，回来时自动接回；侧边栏会标示正在生成的对话。
- **工具调用**：联网搜索（DeepSeek Search API 或 SearXNG），回答附带来源。
- **人设（soul）**：可重复使用的 system prompt，开始对话时选用。
- **提示词库**：收藏提示词，并保存不同模型对同一提示词的回答。
- **定时任务**：像 crontab 一样，在指定时间把固定的提示词发送给选定的模型；可以用文字描述时间，由模型转成 cron，保存前会显示接下来的执行时间供确认。每次执行都是一个新对话。
- **内容呈现**：Markdown、代码高亮与复制、数学公式、Mermaid 图表、HTML 预览（沙箱 iframe）、图片上传。
- **对话管理**：搜索、置顶、归档、自动命名、导出 Markdown、复制整个对话。
- **速度统计**：各模型的首字时间与生成速度。
- **API key 加密存储**：使用 AES-256-GCM 加密，界面上只显示首尾几位。
- **分层设置**：内置默认 < 站点默认 < 个人设置。

## 快速开始

需要 Go 1.27+、Node、pnpm。

```bash
make build            # 先构建 web/dist，再编译进单一可执行文件 ./lm-ground
./lm-ground generate  # 生成 .env（可省略，全部都有默认值）
./lm-ground serve     # 默认 :8600，数据放在 ./data
```

打开 `http://localhost:8600`，第一个注册的账号会成为管理员。

也可以使用 Docker：

```bash
docker compose up -d --build
```

## 命令

不带命令直接运行 `lm-ground` 等同于 `lm-ground serve`。每个命令都接受 `--env` 与 `--data`。

| 命令 | 说明 |
|---|---|
| `lm-ground serve [--addr ADDR]` | 启动服务 |
| `lm-ground generate [--force]` | 生成带注释的 env 文件，并填入随机的 `LMG_SECRET_KEY` |
| `lm-ground user list` | 列出账号 |
| `lm-ground user reset-password NAME [--password-stdin]` | 重置密码并让该用户退出登录；默认打印随机新密码 |
| `lm-ground user promote NAME` / `demote NAME` | 设为或取消管理员（不能取消最后一位管理员） |
| `lm-ground backup [FILE] [--no-key]` | 把数据库、图片与 `secret.key` 打包成 `.tar.gz`，服务运行中也可以执行 |
| `lm-ground doctor [--offline]` | 检查配置、数据库、已保存的 API key 能否解密、端点连接 |
| `lm-ground rekey --generate\|--stdin\|--file [--force]` | 更换加密密钥并重新加密已保存的 API key（需先停止服务） |
| `lm-ground health` | 服务的 `/healthz` 有响应时 exit 0（供容器健康检查使用） |
| `lm-ground version` / `help` | 版本与帮助 |

### 环境（`--env`）

```bash
lm-ground generate --env prod   # 生成 .env.prod
lm-ground serve --env prod      # 使用 .env.prod
lm-ground serve --env /etc/lm-ground/env   # 也可以给文件路径
```

- 不指定时读取工作目录的 `.env`，没有也可以。指定的环境文件不存在则会报错。
- 优先级：命令行参数 > 已存在的环境变量 > env 文件。
- `generate` 不会覆盖已有文件（加 `--force` 才会）。数据目录已经有数据时不会填入 `LMG_SECRET_KEY`，
  避免已保存的 API key 无法解密。

### 备份与恢复

```bash
lm-ground backup                          # 生成 lm-ground-backup-<时间>.tar.gz
mkdir data && tar -xzf 备份.tar.gz -C data  # 恢复：解压到空的数据目录
```

`backup` 使用 `VACUUM INTO` 取得一致的数据库快照。压缩包内含 `secret.key`（可用 `--no-key` 排除），请当作机密保管。
如果使用的是 `LMG_SECRET_KEY`，密钥不在压缩包内，需要另外保存。

### 更换加密密钥

```bash
lm-ground rekey --generate   # 生成新的 LMG_SECRET_KEY 并打印
lm-ground rekey --stdin      # 从标准输入读取自定义的 LMG_SECRET_KEY
lm-ground rekey --file       # 改回使用数据目录内的 secret.key
```

先停止服务再执行，完成后按提示更新 env 文件再启动。只要有任何一条 API key 无法用当前密钥解开，就不会做任何更改。

## 配置

| 参数 | 环境变量 | 默认 | 说明 |
|---|---|---|---|
| `--env` | | `.env` | 环境名称（`prod` → `.env.prod`）或 env 文件路径 |
| `--addr` | `LMG_ADDR` | `:8600` | 监听地址 |
| `--data` | `LMG_DATA` | `./data` | 数据目录（`lm-ground.db`、`images/`、`secret.key`） |
| | `LMG_SECRET_KEY` | 未设置 | API key 的加密密钥。未设置时使用数据目录内的 `secret.key`。直接更改会让已保存的 API key 无法解密，请使用 `lm-ground rekey` |
| | `LMG_REQUEST_LOG` | 关闭 | 设为 `true` 后记录每次发往 LLM server 的 request body 与原始 response，只有管理员能在「請求紀錄」页查看。**管理员因此能读到所有人的对话内容**，启用时所有用户都会看到提示 |
| | `LMG_REQUEST_LOG_DAYS` | `30` | 请求记录保留天数，`0` 为永久保留 |

`GET /healthz` 无需登录，数据库可用时返回 200。Docker 镜像已配置 `HEALTHCHECK`。

## 开发

```bash
make dev-server       # Go API，127.0.0.1:8600
make dev-web          # Vite dev server，http://localhost:5173，/api 会代理到 Go
go test ./...
```

## 结构

- `main.go`、`cli.go`、`admin_cli.go`：命令与参数
- `internal/server/`：HTTP API（账号、端点、对话、生成回答、工具、提示词库、定时任务、图片）与维护功能
- `web/`：React + Vite + Tailwind 前端，`web/embed.go` 把 `web/dist` 内嵌进可执行文件
  - `web/src/components/ui/`：shadcn/ui 组件（`pnpm dlx shadcn@latest add <name>` 添加）
  - `web/src/components/ai-elements/`：来自 AI Elements registry 的组件
  - `web/src/components/logo.tsx`、`web/public/favicon.svg`：标志
  - 图标一律使用 `lucide-react`
