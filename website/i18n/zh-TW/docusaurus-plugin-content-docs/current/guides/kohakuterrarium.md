---
title: KohakuTerrarium
description: "讓每個 KohakuTerrarium creature 有自己的 pairmux 終端機，能啟動跑好幾個小時的工作並在完成時被叫醒，也能讓任何 coding agent 加入團隊。"
---

# KohakuTerrarium

[KohakuTerrarium](https://github.com/Kohaku-Lab/KohakuTerrarium)（KT）可以執行由多個 agent 組成的團隊，
這些 agent 稱為 creature。KT 內建的 shell 工具每次執行指令都會開一個新的 shell。接上 pairmux 後，
creature 的終端機會保留狀態，可以輸入文字，你也能隨時打開並接手。

本頁內容以 macOS 上的 KT 3.0.7 確認過。`--layer` 需要 pairmux v1.19.0 以上。

## 接上一個 creature {#connect-a-creature}

在 creature 的 `config.yaml` 加入 pairmux，並給這個 creature 一個層級名稱：

```yaml
mcp_servers:
  - name: pairmux
    command: pairmux
    args: ["mcp", "serve", "--layer", "trainer"]
```

每個 creature 會啟動自己的伺服器，[專屬的一層](./agent-hierarchy.md#an-agent-outside-pairmux)讓它碰不到
你的終端機，也碰不到其他 creature 的。需要共用終端機的 creature，就用同一個層級名稱。你可以從自己的
終端機看到全部：

```bash
pairmux ls --tree
pairmux attach trainer/train
```

## 跑好幾個小時的工作 {#jobs-that-run-for-hours}

裝上 `pairmux-terrarium` 套件後，creature 啟動工作就可以結束這一回合，有事發生時才被叫醒，
工作執行期間不花任何 token。需要 pairmux v1.20.0 或更新的版本：

```bash
git clone --depth 1 https://github.com/treeleaves30760/pairmux
kt install ./pairmux/integrations/kohakuterrarium
```

可以先試試套件內附的 creature，直接告訴它要執行什麼：

```bash
kt ui @pairmux-terrarium/creatures/long-jobs
```

要加到你自己的 creature，就在它的 `config.yaml` 裡，除了上面的 MCP 伺服器，再加入這兩項：

```yaml
tools:
  - name: pairmux_watch
    type: package
plugins:
  - name: pairmux_keep
    type: package
```

**`pairmux_watch` 會叫醒 creature 一次。** `pairmux_run` 回覆 `running` 之後，creature 帶著終端機名稱
和回覆裡的 `cmd_id` 呼叫它：

```json
{"terminal": "train", "command_id": 1, "pattern": "Traceback|out of memory|loss=nan", "still_minutes": 10}
```

指令結束、某一行符合 `pattern`、畫面連續 `still_minutes` 分鐘沒有變化，或終端機已經不在時，
creature 會收到一則訊息。`pattern` 和 `still_minutes` 可以不填。這項設定存在 KT 的 session 裡。KT 關閉、
更新或被強制結束後，只要恢復那個 session，creature 就會得知這段期間發生的事；還在跑的工作也會繼續留意。

**`pairmux_keep` 讓工作在 KT 結束後繼續跑。** KT 會結束 MCP 伺服器啟動的所有程式，包括這一層的第一個終端機，
以及裡面所有的工作。這個 plugin 會從伺服器外面先開好第一個終端機 `home`。之後要不要結束工作由你決定：
`pairmux kill trainer`。電腦重新開機後，工作不會留下來。

不用這個 plugin 的話，請在 creature 使用之前自己開好這一層，重新開機後也要再做一次：
`pairmux new --name trainer/home`。v1.19.0 只做這一步還不夠，KT 仍會結束大部分的工作，
包括不是 macOS 內建的 Python。

如果 KT 回報這一層「was opened with tmux, which is not on this program's PATH」（從 Dock 啟動 KT 時可能
發生），表示它找不到 tmux。請在這個伺服器的設定加上
`env: {PATH: "/opt/homebrew/bin:/usr/bin:/bin"}`，資料夾以 `which tmux` 顯示的為準。

## 讓任何 coding agent 加入團隊 {#any-coding-agent-in-a-team}

用同一個套件，可以讓在終端機裡執行的 coding agent 成為 creature：OpenCode、Qwen Code、Claude Code、Codex、
agy，或是用 [all-code](https://github.com/treeleaves30760/all-code) 啟動的 agent。KT 負責送訊息給它並收回答案，
agent 仍使用自己的模型、登入、工具與規則，你也可以隨時打開它的終端機。需要 pairmux v1.21.0 或更新的版本，
而且 agent 的 `PATH` 裡也要找得到 `pairmux`。

```yaml
# creatures/checker/config.yaml
name: checker
system_prompt: 你負責檢查其他人的成果，指出哪裡有問題。
controller:
  llm: pairmux-agent/opencode     # 也可以是 claude、codex、agy
```

其他程式都用 `pairmux-agent/any`，寫法和你自己啟動它時一樣：

```yaml
controller:
  llm: pairmux-agent/any
  extra_body:
    program: [alc, opencode]
```

在團隊裡，`output_wiring` 會把一個 creature 的答案交給下一個。對話中會顯示每個 agent 的終端機名稱：

```bash
pairmux ls --tree
pairmux attach kt/checker-3f2a91
```

**agent 提出的問題仍由你決定。** 它要求權限時，KT 會顯示一張卡片，說明它在問什麼、怎麼打開它的終端機。
在終端機裡回答後，這一回合就會繼續。套件不會替你回答。第一次啟動的 agent 可能會先問是否信任這個資料夾，
這時卡片可以讓你重新送出訊息。

**答案怎麼回來。** Claude Code、Codex 和 agy 結束一回合時會通知 pairmux，直接取它們的最後一則訊息。其他
agent 則會被要求用 `pairmux report --file -` 交出答案。請允許它執行這個指令，否則它每次都會問你。如果這類
agent 停住不動又沒有交出答案，會有卡片問你要繼續等、直接採用畫面上的內容，還是停止。

**終端機會留著。** KT 結束後它繼續執行，之後恢復 session 時，會接回同一個 agent 和同一段對話。不再需要的
agent 用 `pairmux kill kt/checker-3f2a91` 結束，要全部結束就用 `pairmux kill kt`。設定 `keep: false` 則會隨
session 一起結束。

| `extra_body` | 用途 |
| --- | --- |
| `program` | 啟動 agent 的方式，可以是清單或一行文字。 |
| `keep` | 設為 `false` 時，關閉 session 就結束終端機。預設 `true`。 |
| `still_seconds` | 需要自己交出答案的 agent，畫面停住幾秒後來問你。預設 60。 |
| `interrupt_keys` | 用來中斷它的按鍵。預設 `[Escape]`，OpenCode 需要按兩次。 |
| `pass_env` | 含有金鑰或 token 的環境變數名稱。沒有列在這裡的，KT 一律不會交給任何程式。 |
| `layer` | 終端機所在的 pairmux [層級](./agent-hierarchy.md#an-agent-outside-pairmux)。預設 `kt`。 |

agent 工作時收到的訊息，會等到下一回合才交給它。想立刻改變方向，可以中斷這一回合，或直接在它的終端機裡
輸入。

這類 agent 用不到 KT 的工具、頻道與模型切換：其他 creature 可以寫訊息給它，它的答案則依 wiring 的設定送出。
KT 自己的規則（例如 `sandbox` plugin）也管不到它。如果 Claude Code 或 agy 需要這些功能，請用 KT 的
`kt-claude-code` 和 `kt-agy` 套件。

## 安全須知 {#what-to-know-about-safety}

- **在 pairmux 終端機裡執行的指令沒有限制。** 只把 pairmux 交給你也願意讓它使用不受限 shell 的 creature。
  你可以用[核准規則](./approval-policy.md)攔下指定的指令，等你決定。
- **KT 的 `sandbox` 外掛和 pairmux 不能一起用。** 這個外掛也會限制 MCP 伺服器，pairmux 碰不到自己的狀態
  資料夾，也連不到 tmux，creature 就拿不到 pairmux 工具。需要 pairmux 的 creature 請不要開這個外掛。
- **在 macOS 上，這個沙盒擋不住 pairmux 的[內建多工器](../compatibility.md)。** 它會擋住 tmux 的 socket，
  但內建伺服器執行期間，沙盒裡的指令可以連上它，在沙盒外執行東西。有使用沙盒的 creature 時，請搭配 tmux
  後端；macOS 和 Linux 只要裝了 tmux，預設就是它。
