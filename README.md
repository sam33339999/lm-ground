<p align="center">
  <img src="web/public/favicon.svg" width="96" height="96" alt="lm-ground">
</p>

<h1 align="center">lm-ground</h1>

<p align="center">
  English · <a href="README_zh-tw.md">繁體中文</a> · <a href="README_zh-cn.md">简体中文</a>
</p>

A self-hosted playground for testing LLM servers on your LAN: multiple users, multiple
OpenAI-compatible endpoints, and several models answering side by side.
The whole service is one binary (Go backend with the React frontend embedded) and stores its data in SQLite.

> The interface is currently in Traditional Chinese.

## Features

- **Endpoints and models side by side**: send one question to several models at once and compare the answers and their speed.
- **Multi-user**: accounts and admins. Endpoints, souls, tools and prompts can each be shared or kept private; conversations can be shared and forked.
- **Answers are generated on the server**: generation continues after you close the tab and is picked up again when you return. The sidebar marks conversations that are still generating.
- **Tool use**: web search (DeepSeek Search API or SearXNG), with sources shown under the answer.
- **Souls**: reusable system prompts you pick when starting a conversation.
- **Prompt library**: keep prompts worth keeping, together with what different models answered.
- **Schedules**: like a crontab for prompts. Send a fixed prompt to chosen models at set times; describe the time in words and a model turns it into a cron expression, shown with its next run times before you save. Each run is a new conversation.
- **Rendering**: Markdown, highlighted code with a copy button, math, Mermaid diagrams, HTML preview (sandboxed iframe), image upload.
- **Conversation management**: search, pin, archive, automatic titles, Markdown export, copy the whole conversation.
- **Speed statistics**: time to first token and generation speed per model.
- **Encrypted API keys**: stored with AES-256-GCM; the UI only shows the first and last few characters.
- **Layered settings**: built-in defaults < site defaults < personal settings.

## Quick start

Requires Go 1.27+, Node and pnpm.

```bash
make build            # builds web/dist, then embeds it into the single binary ./lm-ground
./lm-ground generate  # writes .env (optional, everything has a default)
./lm-ground serve     # listens on :8600, data in ./data
```

Open `http://localhost:8600`. The first account to sign up becomes the admin.

Or with Docker:

```bash
docker compose up -d --build
```

## Commands

Running `lm-ground` with no command is the same as `lm-ground serve`. Every command takes `--env` and `--data`.

| Command | What it does |
|---|---|
| `lm-ground serve [--addr ADDR]` | Start the server |
| `lm-ground generate [--force]` | Write a commented env file with a random `LMG_SECRET_KEY` |
| `lm-ground user list` | List accounts |
| `lm-ground user reset-password NAME [--password-stdin]` | Set a new password and sign the user out; prints a random password by default |
| `lm-ground user promote NAME` / `demote NAME` | Grant or remove the admin role (the last admin cannot be demoted) |
| `lm-ground backup [FILE] [--no-key]` | Pack the database, images and `secret.key` into a `.tar.gz`; safe while the server is running |
| `lm-ground doctor [--offline]` | Check the configuration, the database, whether stored API keys decrypt, and the endpoints |
| `lm-ground rekey --generate\|--stdin\|--file [--force]` | Change the encryption key and re-encrypt stored API keys (stop the server first) |
| `lm-ground health` | Exit 0 if the server answers `/healthz` (for container health checks) |
| `lm-ground version` / `help` | Version and usage |

### Environments (`--env`)

```bash
lm-ground generate --env prod   # writes .env.prod
lm-ground serve --env prod      # uses .env.prod
lm-ground serve --env /etc/lm-ground/env   # a file path works too
```

- Without `--env`, `.env` in the working directory is read if it exists. A named environment whose file is missing is an error.
- Precedence: command-line flags > variables already in the environment > the env file.
- `generate` never overwrites a file unless you pass `--force`. If the data directory already holds data it leaves
  `LMG_SECRET_KEY` unset, so the API keys already stored stay readable.

### Backup and restore

```bash
lm-ground backup                              # writes lm-ground-backup-<time>.tar.gz
mkdir data && tar -xzf backup.tar.gz -C data  # restore: extract into an empty data directory
```

`backup` takes a consistent snapshot of the database with `VACUUM INTO`. The archive contains `secret.key`
(leave it out with `--no-key`), so treat it as a secret. If you use `LMG_SECRET_KEY`, the key is not in the archive
and has to be kept separately.

### Changing the encryption key

```bash
lm-ground rekey --generate   # new random LMG_SECRET_KEY, printed once
lm-ground rekey --stdin      # read your own LMG_SECRET_KEY from standard input
lm-ground rekey --file       # go back to the secret.key file in the data directory
```

Stop the server first, then update the env file as the command tells you before starting again. If any stored API key
cannot be read with the current key, nothing is changed.

## Configuration

| Flag | Environment variable | Default | Description |
|---|---|---|---|
| `--env` | | `.env` | Environment name (`prod` → `.env.prod`) or path to an env file |
| `--addr` | `LMG_ADDR` | `:8600` | Listen address |
| `--data` | `LMG_DATA` | `./data` | Data directory (`lm-ground.db`, `images/`, `secret.key`) |
| | `LMG_SECRET_KEY` | unset | Encryption key for stored API keys. When unset, `secret.key` in the data directory is used. Changing it by hand makes stored API keys unreadable; use `lm-ground rekey` |
| | `LMG_REQUEST_LOG` | off | Set to `true` to record every request body sent to an LLM server and the raw response; only admins can view them. **Admins can then read everyone's conversations**, and every user is shown a notice while it is on |
| | `LMG_REQUEST_LOG_DAYS` | `30` | Days to keep the request log; `0` keeps it forever |

`GET /healthz` needs no login and returns 200 when the database is available. The Docker image has a `HEALTHCHECK`.

## Development

```bash
make dev-server       # Go API on 127.0.0.1:8600
make dev-web          # Vite dev server on http://localhost:5173, /api is proxied to Go
go test ./...
```

## Layout

- `main.go`, `cli.go`, `admin_cli.go`: commands and flags
- `internal/server/`: HTTP API (accounts, endpoints, conversations, generation, tools, prompt library, schedules, images) and maintenance functions
- `web/`: React + Vite + Tailwind frontend; `web/embed.go` embeds `web/dist` into the binary
  - `web/src/components/ui/`: shadcn/ui components (add with `pnpm dlx shadcn@latest add <name>`)
  - `web/src/components/ai-elements/`: components from the AI Elements registry
  - `web/src/components/logo.tsx`, `web/public/favicon.svg`: the logo
  - Icons come from `lucide-react`
