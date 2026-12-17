---
title: 用戶端中斷後接手執行中的 worker
description: "找出還在執行的 worker，取回特定指令的結果或回報，判斷接下來可以安全執行哪些工作。"
---

# 用戶端中斷後接手執行中的 worker

手上還有三項工作在跑，coding agent 卻用完額度、當機或斷線了。**沒收到回應，不代表工作失敗。**
終端機由 pairmux 後端管理，agent 中斷後，終端機仍會繼續執行，紀錄也會繼續寫入。
如果連後端都重新啟動過，原本的窗格就已消失。紀錄還在，但不會據此重新啟動任何工作。

pairmux 只能顯示終端機狀態，無從得知服務供應商的額度或部署是否成功。
先暫停派工，約定由一個人負責操作，再考慮重試。

## 1. 找出原來的 worker {#1-find-the-original-workers}

請在只有自己能看到的主控台執行 **`pairmux --json ls --tree`**（清單可能顯示指令引數）。
使用者、後端（`PAIRMUX_BACKEND`）、通訊端（`PAIRMUX_SOCKET`）、執行階段目錄
（`PAIRMUX_TMPDIR` 或 `TMUX_TMPDIR`）與狀態根目錄（`PAIRMUX_STATE_DIR`）
都要和原本的 agent 相同。指定 worker 時要用該列的 `path`（例如 `lead/checks`），
別只用路徑最後的名稱。

最外層的 `ok` 表示成功列出清單。清單只涵蓋你所在的層級和底下仍在運作的層級，
不會列出每個端點。某一層消失後，該層的 worker 就不會列出來，但仍可用路徑讀取紀錄。
若少了某個 worker，或狀態顯示 `unknown`，請核對環境與先前存下的路徑，再看一次
（`unknown` 通常只是暫時的）。別擴大操作範圍，也別建立替代的 worker。

| 清單狀態 | 該怎麼做 |
|---|---|
| `running` | 別啟動第二個指令。`running` 無法證明工作有進展。`run` 到期時回傳 `status: running`，`wait` 到期時回傳 `timeout`，兩者都不會取消工作。 |
| `awaiting-input` | 別重送工作或按 Enter。先確認提示在問什麼、是否已有人回答。若需要憑證，請用 `wait PATH --human --notify` [交給人類處理](./human-collaboration.md)，不要讀取含有機密資訊的那段紀錄。 |
| `idle` | shell 可能已經空出來了。`idle` 沒有告訴你上個指令的結束碼，請依下方步驟查回。v1.8.0+ 的清單若有 `approval`（文字版顯示 `[approval: ...]`），表示有指令正在等人決定。指令尚未執行，也不會過期。請勿重跑，依回應指示執行 `wait PATH --human --notify --timeout 600s` 等候決定。如果人類已經做了決定，會立即回傳結果。獲核准的 `run` 會回傳 `done` 和結束碼，遭拒則回傳 `denied`。請看[核准政策](./approval-policy.md)。 |
| `dead` | 沒有還能接手的窗格。請保留紀錄，不要執行 `prune`，不要重用名稱（`new` 會將舊紀錄移到 `<name>.prev`，並刪除更早的封存檔），也不要對上層執行 `kill`（會關掉底下所有層級）。人類可以用 [`pairmux export`](./export-replay.md) 留一份副本。 |

## 2. 核對工作和執行結果 {#2-match-evidence-to-the-task}

### Shell 指令（`run`） {#a-shell-command-run}

原本的 `run` 回應會在 `next` 或 `truncated.get_full` 列出指令編號
（例如 `pairmux log lead/checks --cmd 2`）。如果回應遺失，人類可以從 [TUI 的活動檢視](./tui.md#what-a-terminal-has-been-doing)
查到編號。畫面會列出每個指令的 `#N`、內容和開始時間，等 `run` 或 `wait` 記下結束事件後，
也會列出結束碼。

**要取得結束碼**，請等待指令完成。

```bash
pairmux --json wait lead/checks --done --timeout 5s
```

- v1.8.0+：若指令在沒人等候時完成，還沒有 `run` 或 `wait` 回報過結果（例如用戶端在 `run`
  等待期間，或 `run` 回傳 `running` 之後中斷），會立即回傳 `done`，附上 `exit_code` 和輸出，但沒有 `duration_ms`。
- 若指令仍在執行，完成後就會回傳 `done`。對於 `running` 的項目，請把 `--timeout` 設長一點。
  `timeout` 回應的 `next` 會列出再次等待的指令。
- 如果是 `idle` 的項目，`timeout` 表示結果已經送出（例如 `run` 回傳了 `done`，但你沒收到），
  這次等的是*下一個*指令。用 `log` 讀取輸出，再到活動檢視查看已記錄的結束碼。
  v1.7.0 及更舊的版本對閒置的 shell 使用 `--done` 時，一律等待下一個指令。
- 這裡只用 `--done` 就夠了。若再加上 `--idle`，指令完成時仍會回傳 `done`，
  但 shell 沒有結果可回報時會直接回傳 `idle`，不必等下一個指令。畫面停在提示時則回傳 `awaiting-input`。

**要讀取輸出**，請用 `log PATH --cmd N`，即使終端機已結束也能讀。`ok` 只表示讀取成功，
無法判斷指令是否成功，回應也不含結束碼。這種選取方式沒有行數或位元組數上限。
如果指令既沒有結束紀錄，也沒有完成標記，就會一路讀到目前的紀錄末端，可能包含後來的輸出。
請先確認這段內容可以安全讀取，資料量也在可接受的範圍內。只有開始紀錄無法證明指令真的執行過。
若這段內容可能含有機密資訊，`log`、`peek` 和活動檢視都不要看。

### Agent 或程式終端機（`new --cmd`） {#an-agent-or-program-terminal-new---cmd}

模型服務的一個回合沒有 pairmux 指令編號，`--done` 也只適用於 shell（程式終端機會回傳
`E_BAD_ARGS`）。worker 的 `report` 是留在它那一列的留言（`notes` 計數，文字清單顯示
`[notes:1]`），不能當成結束狀態。

若 worker **仍在執行**且不涉及機密資訊，`wait PATH --note` 會立即回傳最近一則未讀留言，
或等下一則留言送達。請用清單上的路徑（在 `lead` 裡用 `reviewer`，從上層則用 `lead/reviewer`）。
只有在 `status` 是 `note` 而且內容確實對應這項工作時，才能把 `output` 當成回報。
`wait --note` 和 `peek` 都會保留未讀狀態，下一次對該終端機執行 `run` 或 `send` 才會標為已讀。
想找更早的回報，或 worker 已結束，請到活動檢視查看所有留言。別重送工作。

### 範例：只重新連線，不派新工作 {#example-reconnect-without-dispatching-anything}

以下輸出經過簡化。用戶端中斷前，`lead/checks` 已回傳 `running`，指令在沒人等候時完成。

```text
$ pairmux ls --tree
ok
  NAME           STATUS   MODE      CMD
  lead           idle     hooks     -  [layer:pairmux-lead]  (…)
  lead/checks    idle     hooks     -  (…)
  lead/probe     dead     sentinel  -  (…)
  lead/reviewer  running  sentinel  -  [notes:1]  (…)
$ pairmux --json wait lead/checks --done --timeout 5s
{"schema":"pairmux.v1","ok":true,"status":"done","terminal":"lead/checks","mode":"hooks","exit_code":0,"output":"…\nchecks passed",…}
$ pairmux --json wait lead/reviewer --note --timeout 5s
{"schema":"pairmux.v1","ok":true,"status":"note","terminal":"lead/reviewer","mode":"sentinel","output":"checks-42 ready for review",…}
```

## 3. 每個 worker 只做一次決定 {#3-decide-once-per-worker}

記下**路徑 → 上次打算做的操作 → 查到的依據 → 接下來由誰做什麼**。
如果是部署或資料移轉，請用唯讀方式查看目的端的回執、修訂版本或工作 ID。
即使結束碼非零，也可能已經寫入部分資料。已送出但還沒完成的工作要繼續追蹤，別重新提交。
確認已達到預期結果後，才能跳過完成的步驟。結果不明時，先暫停並詢問負責人。

收到 `E_BUSY`（其他寫入者持有鎖、指令仍在執行，或有待核准的請求）時，先觀察。
別用 `send` 繞過寫入者，也別在其他地方重複啟動同一份工作。
