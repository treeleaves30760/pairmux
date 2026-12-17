---
title: 安裝與評測 Agent Skills
description: "為 Claude Code、Codex、OpenCode、Cursor、Gemini CLI 等 coding agent 安裝 pairmux skill，再用 S01-S10 評測情境比較表現。"
---

# 安裝與評測 Agent Skills

pairmux 內嵌一套統一的 `SKILL.md` 套件，教 agent 何時該用 pairmux、怎麼跑
`new -> run -> wait/send/log` 這個循環、遇到機密資訊時怎麼交接，以及怎麼解讀
`pairmux.v1` envelope。agent 會先送出工作，估計多久能看到有用的輸出，等一小段有上限的時間
（通常約 30 秒），確認工作有正常啟動，再去處理其他事情或繼續等久一點。
交給人類輸入憑證時，另有一套等待規則，至少要等 300 秒。

這個 skill 建議用 `uv tool install pairmux` 把工具安裝到固定環境，從 v0.6.0 起也可用
`pairmux update` 更新。兩者都要先取得使用者明確授權，agent 在操作終端機的過程中
不得自行安裝或更新。CLI 安裝方式請看[入門](./getting-started.mdx#install)。
除非你明確要求使用 pairmux 子 agent 樹，否則 agent 會沿用原本工具內建的子 agent。
詳見[子 agent 樹（按需啟用）](./guides/subagent-tree.md)。

從 v1.8.0 起，skill 也會教 agent 把[核准政策](./guides/approval-policy.md)暫緩執行的指令（`pending-approval`）
留給你決定。agent 會用 `wait --human --notify` 等你回應，不會重試或換個方式執行。
skill 也說明如何用 `send` → `wait --stable` → `peek --diff` 操作另一個 agent 的終端機介面，
要求 agent 在 `notified` 顯示通知可能沒送達時告訴你，並把 `setup`、`export`、`notify add`、
`approve`、`deny` 和 `policy` 留給你操作。

## 安裝 {#install}

`pairmux setup`（v1.8.0+）會先列出要做的事，再一次替所有偵測到的 agent 安裝 skill。
加上 `--mcp` 也會註冊 MCP server，詳見[入門](./getting-started.mdx#connect-your-coding-agent)。
要手動指定安裝對象，或使用 v1.7.0 及更舊的版本，請用下面的 `skill install`。
對 Cursor 而言，`setup` 會安裝使用者層級的 skill（放在 Cursor 也會讀取的
`~/.claude/skills/` 或 `~/.cursor/skills/`），`skill install -t cursor` 則仍安裝在專案內。

```bash
pairmux skill install --target agents --dry-run
pairmux skill install --target opencode
pairmux skill install -t agy        # Antigravity CLI（antigravity 的別名）
pairmux skill install -t all
```

`-t` 是 `--target` 的簡寫。例如執行 `pairmux skill install -t cline`，
即使 Cline 的設定目錄還不存在，也會安裝它的 skill。

`all` 只會替已有設定目錄的 agent 安裝。Cursor 的安裝位置以目前的工作目錄為準，並非全域安裝。
pairmux 會透過 `~/.gemini/antigravity-cli` 或 `~/.gemini/antigravity` 偵測 Antigravity（`agy`），
透過 `~/.codex` 或 `~/.agents` 偵測 Codex。可用的別名有 `agy` 和 `antigravity-cli`
（→ `antigravity`）、`qwen`（→ `qwen-code`）、`vibe`（→ `mistral-vibe`）、
`factory`（→ `droid`）、`kimi-code`（→ `kimi`）。

安裝全程可離線進行，複製的是**目前執行檔內嵌的套件**。最新的原始碼和遠端 skill 都不會用到。
實際安裝和 `--dry-run` 都會列出 CLI 版本與套件的 SHA-256。經授權更新 CLI 後，請用新版執行檔
再跑一次 `pairmux skill install --target all`，然後重新啟動或重新載入 coding agent。
若修改了原始碼裡的 skill，要先重新建置才能安裝變更。執行舊版執行檔可能會裝回舊套件。

每次安裝都會覆寫套件內的同名檔案，包含你在本機做的修改。其他檔案會保留，
像 `~/.codex/skills/pairmux/` 這類舊目錄也不會搬移或刪除。更新前請先備份自行修改過的套件檔案。

計算摘要時，先把路徑分隔符號統一為斜線，依相對路徑排序，把每一筆
`path + NUL + SHA-256(file bytes)` 依序串接後再算一次 SHA-256（內層雜湊值使用原始位元組）。
這樣即使 CLI 版本沒變，也能辨識只有 skill 改過的情況。

| 安裝對象 | 安裝目錄 |
|---|---|
| `claude-code` | `~/.claude/skills/pairmux/` |
| `codex` | `~/.agents/skills/pairmux/` |
| `gemini` | `~/.gemini/skills/pairmux/` |
| `cursor` | 相對於專案目錄的 `.cursor/skills/pairmux/` |
| `opencode` | `~/.config/opencode/skills/pairmux/` |
| `copilot` | `~/.copilot/skills/pairmux/` |
| `windsurf` | `~/.codeium/windsurf/skills/pairmux/` |
| `kiro` | `~/.kiro/skills/pairmux/` |
| `amp` | `~/.config/amp/skills/pairmux/` |
| `cline` | `~/.cline/skills/pairmux/` |
| `roo-code` | `~/.roo/skills/pairmux/` |
| `kilo-code` | `~/.kilo/skills/pairmux/` |
| `droid`（Factory） | `~/.factory/skills/pairmux/` |
| `antigravity`（Antigravity／`agy`） | `~/.gemini/config/skills/pairmux/` |
| `qwen-code` | `~/.qwen/skills/pairmux/` |
| `goose` | `~/.config/goose/skills/pairmux/` |
| `crush` | `~/.config/crush/skills/pairmux/` |
| `augment` | `~/.augment/skills/pairmux/` |
| `continue` | `~/.continue/skills/pairmux/` |
| `junie` | `~/.junie/skills/pairmux/` |
| `trae` | `~/.trae/skills/pairmux/` |
| `trae-cn` | `~/.trae-cn/skills/pairmux/` |
| `qoder` | `~/.qoder/skills/pairmux/` |
| `codebuddy` | `~/.codebuddy/skills/pairmux/` |
| `iflow` | `~/.iflow/skills/pairmux/` |
| `lingma` | `~/.lingma/skills/pairmux/` |
| `openhands` | `~/.openhands/skills/pairmux/` |
| `mistral-vibe` | `~/.vibe/skills/pairmux/` |
| `devin` | `~/.config/devin/skills/pairmux/` |
| `rovodev` | `~/.rovodev/skills/pairmux/` |
| `tabnine` | `~/.tabnine/agent/skills/pairmux/` |
| `forgecode` | `~/.forge/skills/pairmux/` |
| `zencoder` | `~/.zencoder/skills/pairmux/` |
| `command-code` | `~/.commandcode/skills/pairmux/` |
| `grok` | `~/.grok/skills/pairmux/` |
| `hermes` | `~/.hermes/skills/pairmux/` |
| `cortex` | `~/.snowflake/cortex/skills/pairmux/` |
| `kimi` | `~/.agents/skills/pairmux/`（`~/.kimi` 存在時，`all` 會安裝到這裡） |
| `warp` | `~/.agents/skills/pairmux/`（`~/.warp` 存在時，`all` 會安裝到這裡） |
| `zed` | `~/.agents/skills/pairmux/`（`~/.config/zed` 存在時，`all` 會安裝到這裡） |
| `pi` | `~/.agents/skills/pairmux/`（`~/.pi/agent` 存在時，`all` 會安裝到這裡） |
| `agents` | `~/.agents/skills/pairmux/`（為相容共用標準而保留的別名） |

`codex`、`kimi`、`warp`、`zed`、`pi` 和 `agents` 刻意共用同一個開放的 Agent Skills
目錄，`all` 只會寫入該位置一次。Antigravity 也會讀取 Gemini CLI 的 `~/.gemini/skills/`，
同名的 skill 只顯示一次，因此同時安裝 `gemini` 和 `antigravity` 沒有問題。
請以配套的 [`pairmux-skills`](https://github.com/treeleaves30760/pairmux-skills) 儲存庫為準，裡面有完整的安裝位置對照表。
執行檔內嵌的副本會在發布時同步更新。

## 跨 agent 評測 {#cross-agent-evals}

S01-S10 測試涵蓋會自行結束的指令、執行時間較長的指令、大量紀錄、確認提示、機密資訊交接、
REPL、分頁器、開發伺服器、按 Ctrl-C 後恢復工作，以及人類留言。評測工具會為每次測試
複製一份獨立的工作樹，使用專屬的 tmux 端點，並透過 PATH 上的代理程式記錄完整的 pairmux argv。
pairmux 的原始碼裡沒有這套評測工具。請複製配套儲存庫，從它的根目錄執行以下指令
（請看[評測 README](https://github.com/treeleaves30760/pairmux-skills/blob/main/evals/README.md)）。

```bash
git clone https://github.com/treeleaves30760/pairmux-skills.git
cd pairmux-skills
python3 evals/run.py --agent opencode --model opencode/big-pickle --scenario S01-S10 --repeat 3
python3 evals/run.py --agent claude --scenario S01-S09
python3 evals/run.py --agent codex --scenario S01-S06,S08
```

每次執行都會以 JSONL 寫下各次測試結果，另產生 JSON 和 Markdown 摘要，列出通過率、
步驟數、實際耗時、失敗類別、工具與模型版本，以及產出檔案的路徑。
跨 agent 評測至少要先用 OpenCode Big Pickle 做初步檢查。這個模型別名對應的模型可能隨時間改變，
因此重複測試很重要。
