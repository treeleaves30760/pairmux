---
title: 整合
description: "用 pairmux 開發儀表板、編輯器面板或負責監督的 agent。透過 events 的 JSON 串流追蹤所有終端機，再用 --json envelope 或 MCP 工具操作。"
---

# 整合

你可以在 pairmux 上開發自己的工具。無論是列出所有 agent 的桌面應用程式、網頁儀表板、
編輯器側邊面板，還是管理其他 agent 的 agent，都需要兩種能力：**追蹤**整棵樹裡每個終端機的變化，
以及**操作**這些終端機。pairmux 用一般指令提供這兩種能力，讓你的工具直接沿用 CLI 的規則
（操作範圍、忙碌時的鎖定和機密資訊處理），不用自己再實作一次。

![概念圖：你在最上層，lead 操作多個 worker，各個 worker 再操作自己的子 agent。前端透過 events、--json、MCP 和 skill 讀取同一棵樹。](/img/concept-agent-tree.svg)

| 你要開發的工具 | 如何追蹤 | 如何操作 |
|---|---|---|
| 圖形介面、儀表板或編輯器面板 | `pairmux events --tree`（串流） | `pairmux --json <command>` |
| 負責監督的 agent（shell 工具） | `pairmux events --tree --wait` | `pairmux <command>` |
| 負責監督的 agent（MCP） | `pairmux_events` 工具 | 其他 `pairmux_*` 工具 |
| 本機的 coding agent | — | [`pairmux setup`](cli-reference.md#setup-v180)（英文）（v1.8.0+，安裝 skill，可選擇加上 MCP） |
| 教 agent 使用 pairmux 的外掛 | — | [`pairmux skill install`](./skills.md) |

## 用 `pairmux events` 追蹤變化 {#follow-pairmux-events}

`pairmux events` 以 **JSON Lines** 格式列出所有終端機，每行一個物件，
直到你中斷執行，或讀取端關閉管線為止。完整旗標請看 [CLI 參考](cli-reference.md#events)（英文）。

管線關閉後要等到下次寫入才會被發現。如果所有終端機都沒有變化，串流就不會寫入任何資料，
前端當機後串流也可能繼續執行。啟動時加上 `--exit-with-parent`，啟動串流的行程一結束，
串流就會在最後送出一行 `end` 後結束，`reason` 為 `parent-exited`。
需要讓串流在啟動它的行程結束後繼續執行時，請省略這個旗標，例如 `nohup pairmux events > file &`。

有兩種情況偵測不到：

- 啟動串流的行程是 pid 1（前端在容器裡是 PID 1、由 systemd 單元或 launchd agent 啟動）。
  因為 pid 1 的生命週期比串流長，這個旗標不會生效。
- 在 macOS 和 Linux 上，啟動串流的行程在 `pairmux` 啟動前就結束了，
  例如 `sh -c 'pairmux events --exit-with-parent &'`。

```text
pairmux events [--tree] [--interval 1s] [--no-snapshot] [--status S,S] [--max N] [--timeout D] [--exit-with-parent]
```

```bash
pairmux events --tree
```

```json
{"schema":"pairmux.events.v1","seq":1,"ts":"2026-11-17T15:00:01.05Z","type":"snapshot","terminals":[{"name":"lead","status":"idle","mode":"hooks","child_socket":"pairmux-lead","path":"lead"},{"name":"tests","status":"idle","mode":"hooks","path":"lead/api/tests"}]}
{"schema":"pairmux.events.v1","seq":2,"ts":"2026-11-17T15:00:01.68Z","type":"changed","path":"lead/api/tests","terminal":{"name":"tests","status":"running","mode":"hooks","current_cmd":"go test ./...","lock_holder":81423,"path":"lead/api/tests"},"changes":["status","current_cmd","lock_holder"],"from":"idle"}
{"schema":"pairmux.events.v1","seq":3,"ts":"2026-11-17T15:00:05.88Z","type":"changed","path":"lead/api/tests","terminal":{"name":"tests","status":"idle","mode":"hooks","path":"lead/api/tests"},"changes":["status","current_cmd","lock_holder"],"from":"running"}
```

### 事件類型 {#event-types}

| `type` | 發生時機 | 欄位 |
|---|---|---|
| `snapshot` | 第一行，除非加了 `--no-snapshot` | `terminals`：所有資料列，和 [`ls --tree --json`](cli-reference.md#ls)（英文）顯示的相同 |
| `added` | 出現終端機（剛建立，或新的一層開始運作） | `path`、`terminal` |
| `changed` | 該列有受追蹤的欄位變動（見 `changes`） | `path`、`terminal`（更新後的資料列）、`changes`、`from`（狀態改變時記錄先前的狀態） |
| `removed` | 終端機從清單消失（紀錄已清除或所在層級已關閉） | `path` |
| `end` | 串流因 `--max`、`--timeout` 或 `--exit-with-parent` 結束（若是收到訊號而結束，就沒有 `end` 這一行） | `reason`：`max`、`timeout` 或 `parent-exited` |

每行都有 `schema`（`pairmux.events.v1`）、`seq`（同一條串流裡的 1、2、3……）和
`ts`（RFC 3339，UTC）。`changes` 會從以下欄位中列出有變化的項目：
`status`、`current_cmd`、`lock_holder`、`notes`、`child_socket`、`mode`、`approval`
（v1.8.0+：[核准政策](./guides/approval-policy.md)產生新請求，或請求已有決定。該列的 `approval` 物件會包含請求內容）。

`--status S,S` 只保留變化後終端機處於所列狀態之一的 `added` 和 `changed` 事件。
也可以指定 `pending-approval`（v1.8.0+），只看出現新核准請求的變化。
`removed` 事件一律會送出，`--status` 也不會篩選 `snapshot`。

終端機結束後，因為紀錄還在，清單上仍有這一列，狀態是 `dead`。你會收到 `changed` 事件，
`from` 是先前的狀態，`terminal.status` 是 `dead`。等有人清掉紀錄後才會收到 `removed`。

**輸出本身不會產生事件。** 新輸出只會改變該列的 `last_activity`。資料列會帶著這個欄位，
但它不會觸發新的一行，以免串流湧入大量事件。等使用者開啟該終端機時，
再用 `pairmux --json peek <path>` 或 `log` 讀取內容。

### 資料列 {#rows}

每一列和 `ls` 的資料列相同，有 `name`、`status`（`running`、`idle`、`awaiting-input`、
`dead`、`unknown`）、`mode`，有資料時還會包含 `current_cmd`、`lock_holder`（持有寫入鎖的 pid）、
`notes`（未讀的人類留言數）、`last_activity`、`child_socket`（這個終端機管理的層級）和
`path`（從串流所在的端點指定這個終端機的路徑）。請用 `path` 當作穩定的識別鍵。

### 省略 `--tree` 時 {#without---tree}

串流只涵蓋一層，也就是執行指令時指定的端點（`--socket`、`PAIRMUX_SOCKET` 或預設值）。
加上 `--tree` 就會涵蓋該層及其底下所有仍在運作的層級，前端幾乎都需要這種模式。

要從 shell 快速查看，可以把每行精簡成只顯示有什麼變化。

```bash
pairmux events --tree | jq -c '{type, path, status: .terminal.status}'
```

## 用 `pairmux --json <command>` 操作終端機 {#act-pairmux---json-command}

前端提供的每項操作都對應一個 pairmux 指令。以子行程執行，加上 `--json`，
就會印出一個 `pairmux.v1` [envelope](cli-reference.md#the-envelope-schema)（英文）。

| 介面上的按鈕 | 指令 |
|---|---|
| 新增 agent | `pairmux --json new --name <path> --cmd "claude" --cwd <dir>` |
| 執行 | `pairmux --json run <path> "<command>" --timeout 60s` |
| 輸入一行 | `pairmux --json send <path> --text "<line>" --enter` |
| 顯示畫面 | `pairmux --json peek <path> --screen` |
| 歷史紀錄 | `pairmux --json log <path> --cmd <n>`／`--grep <re>`／`--range A:B` |
| 留言 | `pairmux --json note <path> "<text>"` |
| 終止／清理 | `pairmux --json kill <path>`、`pairmux --json prune [<path>]` |

先檢查 `ok`。失敗時，`error.code` 是穩定的錯誤代碼（`E_BUSY`、`E_NO_TERMINAL`、`E_SCOPE` 等），
`error.hint` 則是寫給人看的說明。`next` 按順序列出收到回應後該做什麼。
其中可能有安全提醒，或需要自行替換的內容，請當成建議顯示給使用者，不要自動執行。

**接手終端機**是唯一不用 JSON 呼叫的操作，因為 `pairmux attach <path>` 需要真正的終端機。
如果圖形介面內嵌終端機元件（PTY 搭配 xterm.js，或原生終端機檢視），
就在元件裡執行 `pairmux attach <path>`。其他前端則開啟使用者的終端機模擬器執行該指令。
使用者離開連線（`Ctrl-b d`）後，行程就會結束。

## 用 `pairmux events --wait` 監督 {#supervise-pairmux-events---wait}

agent 無法一直讀取永不結束的串流。`--wait` 把 `events` 變成會阻塞的呼叫，
只要任一終端機有變化，就回傳**一個** `pairmux.v1` envelope。

```bash
pairmux events --tree --wait --status awaiting-input,dead --timeout 30m
```

```text
changed
  changed lead/api/tests  running → awaiting-input  (status, lock_holder)
next:
  pairmux peek lead/api/tests   # 需要輸入，請先讀提示再回答
  pairmux events --wait --tree --status awaiting-input,dead   # 繼續監看
```

![agent 的終端機：先執行 ls --tree，子 agent 遇到通關密語提示時 events --wait 回傳，接著執行 peek。](/img/cli-supervise.svg)

envelope 裡的 `events` 陣列和串流使用相同的物件，只少了 `schema` 和 `seq`。
`status` 會是 `changed`，若到期前沒有符合條件的事件（預設 10 分鐘）則是 `timeout`，
若發生變化前就因為收到訊號或 `--exit-with-parent` 而停止，則是 `interrupted`。
等待中斷時結束碼仍是 0，請再執行一次，不必延長逾時期限。`--max N` 會等到 N 次變化，
`--status` 的篩選方式和串流相同。透過 MCP 時，對應的工具是 `pairmux_events`，
引數為 `tree`、`status`、`max` 和 `timeout`。

## 用戶端範例 {#a-reference-client}

這個精簡的 Python 前端核心用 dict 保存所有終端機的狀態，逐一處理收到的事件。

```python
import json
import subprocess

fleet = {}  # 路徑對應到資料列

proc = subprocess.Popen(["pairmux", "events", "--tree", "--exit-with-parent"],
                        stdout=subprocess.PIPE, text=True)
for line in proc.stdout:
    ev = json.loads(line)
    if ev.get("schema") != "pairmux.events.v1":
        continue  # pairmux 版本不相容，請提醒使用者升級
    if ev["type"] == "snapshot":
        fleet = {row["path"]: row for row in ev["terminals"]}
    elif ev["type"] in ("added", "changed"):
        fleet[ev["path"]] = ev["terminal"]
        if ev["terminal"]["status"] == "awaiting-input":
            print(f"{ev['path']} needs you — open it with: pairmux attach {ev['path']}")
    elif ev["type"] == "removed":
        fleet.pop(ev["path"], None)
    # redraw(fleet)


def act(*args):
    out = subprocess.run(["pairmux", "--json", *args], capture_output=True, text=True).stdout
    return json.loads(out.strip().splitlines()[-1])
```

`--exit-with-parent` 會讓 `pairmux events` 隨著這個行程一起結束，前端當機也不會留下仍在執行的串流。

只要能啟動行程並逐行讀取，不論用哪種語言都能套用這個循環，例如 Tauri 或 Electron 主行程、
VS Code 擴充功能主機、Go 或 Rust 常駐程式。

## 前端在樹裡的位置 {#where-your-front-end-sits-in-the-tree}

前端的權限取決於誰啟動它。

- 由人類啟動（環境裡沒有 `PAIRMUX_SCOPE`）時，前端位於**最上層**，和 TUI 一樣可以看到並操作每一層。
- 在 pairmux 終端機裡啟動時，會繼承該終端機的操作範圍。只能追蹤和操作它底下的子樹，往上操作會收到 `E_SCOPE`。agent 為自己的 worker 製作儀表板時，這樣的預設值正好合用。

範圍限制讓願意配合的 agent 各自在所屬層級工作，無法提供使用者間的安全隔離。

## 機密資訊 {#secrets}

事件不會帶終端機輸出，因此訂閱端不會從輸出看到窗格裡鍵入的內容。
`run`、`peek`、`log` 回傳的 envelope 則可能包含輸出。pairmux 會盡量避免洩漏資訊
（`wait --human` 不回傳輸出，辨識出機密提示時也絕不建議用 `send`），但前端顯示的任何輸出
都應比照終端機的捲動紀錄處理。絕對不要提供「替 agent 輸入密碼」按鈕。
憑證提示要交給人類 attach 後親自回答。

## 相容性與穩定性 {#stability}

- `pairmux.v1`（envelope）和 `pairmux.events.v1`（事件）只會擴充。次版本可能新增欄位、`type` 值、`changes` 裡的名稱和錯誤代碼。遇到不認識的項目請忽略。
- 移除欄位或更改其意義時，會改用新的結構識別碼（`pairmux.events.v2`），並在[更新紀錄](changelog.md)（英文）公告。
- 預設輸出、提示和 `next` 裡的註解都是寫給人看的文字，任何版本都可能更動。程式只應解析 JSON。
- 每行事件或每次回應都要檢查 `schema`。若用到 v1.2 之後新增的功能，例如 `events`，啟動時也要檢查一次 `pairmux version`。

## MCP 和 skill {#mcp-and-skills}

要連接自己電腦上的 coding agent，請執行 `pairmux setup`（v1.8.0+）。它會替每個偵測到的
agent 安裝 skill，加上 `--mcp` 也會為 Claude Code、Codex、Cursor 和 OpenCode 註冊 MCP server
（請看 [CLI 參考](cli-reference.md#setup-v180)（英文））。以下是手動設定方式，v1.7.0 和更舊的版本也適用。

`pairmux mcp serve` 透過 stdio 把相同的操作提供給任何 MCP client，形式是有明確型別的 MCP 工具
（`pairmux_new`、`pairmux_run`、`pairmux_wait`、`pairmux_events` 等）。
各工具都以結構化內容回傳 `pairmux.v1` envelope。請設定用戶端，讓它以引數
`["mcp", "serve"]` 啟動 `pairmux`，外層的設定鍵名稱依用戶端而異。
`pairmux skill install` 會安裝 agent skill，教 agent 何時該用這些功能、怎麼操作，
以及如何監督子 agent。詳見 [安裝與評測 Agent Skills](./skills.md)。
