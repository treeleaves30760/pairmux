---
title: Agent 階層
description: "在各自的層級啟動 worker，用 ask 或 tell 交付工作，以 wait --turn 收取回答，並掌握整棵樹的動態。"
---

# Agent 階層

在 pairmux 終端機裡執行的 agent，自己也能用 pairmux。它開的終端機都會落在**下一層**，
使用專屬端點。因此負責協調的 agent 可以啟動多個 worker，每個 worker 又能啟動自己的子 agent。
各層彼此獨立，跨層同名也不會衝突。在哪一層執行 `ls` 就會列出那一層的終端機，
而關掉一個終端機會一併關掉底下所有層級。

![概念圖：你在最上層，lead 操作 api 和 web 兩個 worker，api 又操作 tests、lint 和 release 三個子 agent。回報逐層往上傳，通關密語提示交給你處理，各個前端讀取同一棵樹。](/img/concept-agent-tree.svg)

```text
you (human, your own terminal)       ← the top: no scope, drives everything
└─ lead      claude                  ← layer "pairmux"
   ├─ api    codex                   ← layer "pairmux-lead"
   │  └─ tests  shell                ← layer "pairmux-lead-api"
   └─ web    claude
```

## 只能往下控制，不能往上 {#control-flows-down-never-up}

pairmux 會為建立的每個終端機指定**範圍**，起點就在它的下一層。終端機裡的行程
只能操作這一層及其底下的所有層級。

| 在 `api` 的窗格裡執行 | 結果 |
|---|---|
| `pairmux ls`、`pairmux run tests "go test ./..."` | 允許，這是它自己管理的層級 |
| `pairmux --socket pairmux-lead-api-tests ls` | 允許，這是更下層的端點 |
| `pairmux --socket pairmux ls`（最上層） | `E_SCOPE` |
| `pairmux --socket pairmux-lead send web --text …`（同層的另一個終端機） | `E_SCOPE` |
| `pairmux --socket pairmux-lead kill api`（從上一層操作自己） | `E_SCOPE` |
| `pairmux report "API done; 3 tests added"` | 允許，這是唯一能往上傳遞訊息的管道 |

所以樹的最上層，也就是你在自己的終端機裡執行的 agent，或從 TUI 啟動的工作階段，
都不會受下層控制。只有人類（未設定範圍的行程）能操作最上層。

範圍限制是**給願意配合的 agent 用的防護措施，無法提供安全隔離**。每一層都以同一個
使用者身分執行，行程只要刻意清除 `PAIRMUX_SCOPE` 就能脫離限制。它能確實防止的常見失誤是
agent 從提示、紀錄或自己的操作說明裡複製 `--socket`，結果把字打進從沒交給它的終端機。
早期版本的 pairmux 建立的終端機沒有範圍設定，要重新建立後才會受到限制。

## 用路徑指定任一下層終端機 {#reach-any-descendant-by-path}

負責協調的 agent 不必知道各端點的名稱怎麼產生。從目前的位置出發，用相對路徑就能指定下層終端機。

```bash
pairmux ls --tree                       # 整棵子樹，每一列都附上路徑
pairmux peek api/tests                  # api 管理的那一層裡的 tests 終端機
pairmux run api/tests "go test ./..." --timeout 30s
pairmux wait api/tests --done --timeout 120s
pairmux new --name api/lint --cmd "npm run lint -- --watch"   # 直接在 api 管理的層級建立
pairmux kill api/tests
```

回應也沿用相同的路徑。`terminal` 會是 `api/tests`，`next` 建議的每個指令也都會指定
`api/tests`，照著做就不會跑錯層。每次執行 `wait`、`tell` 或 `ask`，都可以指定**同一層**的多個終端機，
例如 `wait api/tests,api/lint --done --all`。不同層的終端機要分開下指令。

## 在 pairmux 外面執行的 agent {#an-agent-outside-pairmux}

不在 pairmux 終端機裡執行的 agent 沒有範圍限制，所以用 `pairmux mcp serve` 接上的 MCP 用戶端，
操作的是你自己的那一層。用 `--layer` 給它專屬的一層（v1.19.0+）：

```json
{"command": "pairmux", "args": ["mcp", "serve", "--layer", "trainer"]}
```

它的位置就等於在名為 `trainer` 的終端機裡執行的 agent：可以操作自己開的終端機和更下層的終端機，
碰不到你的，也碰不到其他層的。兩個名稱不同的用戶端可以各有一個叫 `job` 的終端機。你用
`trainer/job` 指定它：

```bash
pairmux ls --tree              # trainer/job 會和你自己的終端機一起列出
pairmux attach trainer/job     # 進去看、接手、再交還
pairmux kill trainer           # 結束這一層和裡面的所有東西
```

用戶端結束後，這一層還會留著。用同一個名稱重新啟動的用戶端，會看到終端機保持原樣。想共用終端機的
用戶端，就用同一個名稱。`pairmux kill trainer` 會結束這一層和底下的所有終端機；`pairmux kill --all`
會讓它繼續執行，並告訴你。層和終端機不能同名；不再使用的層，用 `pairmux prune trainer` 釋放名稱。

有些用戶端會結束 MCP 伺服器啟動的所有程式，這一層也包括在內，
[KohakuTerrarium](./kohakuterrarium.md#jobs-that-run-for-hours) 就是如此。先用
`pairmux new --name trainer/home` 自己開好這一層，裡面的終端機就會留著。

## 和 worker 對話 {#talking-to-a-worker}

在 v1.12.0+，等 worker 顯示輸入提示後，試著執行 `pairmux ask api "Which tests cover GET /users?"`。
如果 `agent.hooks` 是 `active`，[`ask`](cli-reference.md#ask)（英文）會在 `output` 回傳 worker 自己寫的最後一則訊息。
CLI 會不會回報回合，取決於它的版本與作業系統；從 v1.15.0 起，啟動 worker 前可以先執行 `pairmux doctor`，它會列出本機已安裝的各個 CLI（`claude`、`codex`、`agy`）會回報什麼。
第一則訊息會請 worker 用 `DONE`、`BLOCKED` 或 `QUESTION` 開頭。採信回答之前，請先查核它提供的依據。

Claude Code 2.1.76 以上版本透過 `--plugin-dir` 從終端機的狀態目錄載入[回合 hook](cli-reference.md#agent-hooks)（英文）。
啟動它的工具仍可持續更新原本的 `--settings` 檔。使用 `--bare --agent-hooks` 時，
pairmux 只會加上旗標，原有的引數和這些引數指定的檔案都會保持原樣。

如果有三個 agent，就讓負責協調的那一個把互不相依的工作交給它管理的 `a`、`b` 兩個 worker。
[`tell`](cli-reference.md#tell)（英文）送達後就會回傳，因此兩邊可以同時工作。

```bash
pairmux tell a "Find callers that assume GET /users always returns a row."
pairmux tell b "Find tests that exercise GET /users with no rows."
pairmux wait a,b --turn --timeout 30m
```

開始等待前，先檢查兩次送達的結果。收到 `pasted` 表示 pairmux 還沒按 Enter，請查看該
worker 的畫面。兩則訊息都送出後，`wait` 會在 `terminal` 欄位指出哪個 worker 最先完成或需要你決定。
如果先收到 `a` 的 `turn-end`，請用 `pairmux wait b --turn` 收取另一個回答。讀過的回答在下次輸入前
仍可取得。收到 `timeout` 時，先查看畫面，再繼續等。

要一次收齊兩個回答，在等待回合結束的指令裡加上 `--all` 即可。
要問兩個模型同一個問題，可以用 `pairmux ask a,b "Which empty-list cases are missing?"`。
無論用哪種方式，都請依照指定終端機的順序逐一查看 `results` 裡的回答。
如何運用這些回答，請看[協調工作的範例](#a-coordinator-recipe)。

`blocked` 表示 agent CLI 正在等你做決定。請讀取 `output`，並用 `peek NAME --screen` 查看畫面。
只回答你有權處理的提示。需要交給人類時，用 `wait NAME --human --notify` 交接，
接著再用 `wait NAME --turn` 繼續等。啟用[原生 hook](cli-reference.md#agent-hooks)（英文）的 Codex 0.177.3+ 會回報權限提示，
遭拒或按下 Esc 時回傳 `turn-failed`。如果只有 `notify`，收到 `timeout` 時請查看畫面上有沒有提示。

如果已啟用 hook 的 worker 在回合結束或中止時沒有觸發結束 hook（例如訊息被系統攔截，或達到用量上限），
只要畫面上的文字連續 30 秒沒有變化，pairmux 的 `wait --turn` 就會寫入 `turn_quiet` 並回傳 `status: stable`。
這會結束該回合，讓 `agent.state` 回到 `idle`，下一次 `tell` 或 `ask` 就能正常送出。
`ask` 會把靜止的畫面放進 `output`；這只是畫面內容，不是 agent 回報的最終訊息，處理前請先用 `peek NAME --screen` 確認。
在 `--all` 收集多個終端機時，該列會以 `stable` 結算，不會中斷其他 worker。

### 用 `--until` 等到真正的最終回答 {#wait-past-interim-turns-with---until}

有些 agent CLI 會在自己啟動的指令還在跑的時候就先結束回合，回報一句「測試正在執行」之類的話，
等指令跑完再自己開始下一個回合。這時 `ask` 或 `wait --turn` 拿到的是中途的訊息，不是結果。

做法是在任務說明裡要求固定的結尾行，例如在 `brief.md` 最後寫上
「End with a line starting `STATUS:`」，再把這一行的樣式交給 `--until`（v1.14.0+）：

```bash
pairmux ask worker --file brief.md --until '(?m)^STATUS:'
```

`--until` 接受 Go 正規表示式，比對的是回合的完整最終訊息。訊息不符合的回合會被略過，
pairmux 繼續等下一個回合；符合時才回傳，並帶有 `until: "matched"`。

如果回合結束時訊息不符合，之後畫面連續 30 秒（可用 `PAIRMUX_TURN_QUIET` 調整）沒有變化，
而且 agent 自你的訊息送出後啟動的行程都不再執行中，pairmux 才會回傳這個回合，並標示 `until: "unmatched"`：
agent 看起來已經做完，但沒有寫出你要的結尾行。如果背景工作已與 agent 脫離關係，pairmux 不會看到它；
無法讀取行程表時則只依靜止畫面判斷，`next` 會說明如何調高 `PAIRMUX_TURN_QUIET` 再等一次。

`blocked`、`turn-failed`、`pending-approval`、`dead` 和 `stable` 不受 `--until` 影響，仍然立刻回傳。
逾時的時候，`next` 會說明有幾個回合因為不符合而被略過；被略過的回合不會被標成已讀，
所以不加 `--until` 的 `pairmux wait worker --turn` 仍然拿得到最新的那一個。

## 往上回報 {#report-upward}

worker 不必等人詢問，工作還沒做完也能用 `report` 主動回報進度。
這會在管理該 worker 的那一層，於 worker 自己那一列留下留言。

```bash
# 在 api 的窗格裡
pairmux report "The API schema changed. Please alert the web worker."
```

負責協調的 agent 下次對 `api` 執行 `run`／`peek` 時，就會在 `notes` 收到留言。也可以直接等候回報。

```bash
# lead 等待任一個 worker 回報
pairmux wait api,web --note --timeout 1800s
```

`report` 是唯一能指定呼叫端所在層級以上對象的指令。若已啟用 hook，
上層用 `ask` 或 `wait --turn` 時，一般回答就會自動傳回。

## 用 `events --wait` 監看，不必輪詢 {#supervise-without-polling-events---wait}

同時管理好幾個 worker 時，不必逐一反覆呼叫 `peek`。只要呼叫一次，等子樹裡出現任何變化，
就會立即收到回應，得知哪裡變了、接下來該做什麼。

```bash
# lead：等到任一個 worker 或下層 worker 需要輸入或結束
pairmux events --tree --wait --status awaiting-input,dead --timeout 30m
```

![agent 的終端機：ls --tree 列出所有終端機，lead/api/tests 出現通關密語提示時 events --wait 回傳，peek 顯示提示並提醒要交給人類處理。](/img/cli-supervise.svg)

`--status` 只保留變化後終端機處於指定狀態（`running`、`idle`、`awaiting-input`、`dead`）的事件。
不加這個旗標，任何變化都會讓呼叫在第一時間回傳。`--max N` 會等到有 N 次變化才回傳。
收到 `timeout` 時，回應的 `next` 會列出同一個呼叫並延長期限。透過 MCP 請用 `pairmux_events`。
worker 的 `agent.state` 可能已經改變，終端機的 `status` 卻一直是 `running`。
要看到這些變化，請省略 `--status`。用 `wait --turn` 收取回答，用 `wait --note`
等候特定 worker 的 `report`。

## 每個終端機帶有哪些環境變數 {#the-environment-each-terminal-carries}

| 變數 | `pairmux-lead` 這層的 `api` 終端機裡的值 |
|---|---|
| `PAIRMUX_NAME` | `api` |
| `PAIRMUX_SOCKET` | `pairmux-lead-api`，它自己執行 `pairmux` 指令時使用的端點 |
| `PAIRMUX_SCOPE` | `pairmux-lead-api`，它能操作的最高層級 |
| `PAIRMUX_OWNER_SOCKET` | `pairmux-lead`，`report` 寫入的位置 |

## 用 `pairmux tui` 監看和操作整棵樹 {#watching-and-steering-the-tree-pairmux-tui}

`pairmux tui` 是人類管理整棵樹的主控台。在自己的終端機直接執行 `pairmux ls`（或 `list`）
也會開啟它。agent、管線和加上 `--json` 的呼叫則照常取得清單。

![pairmux TUI：左邊是即時顯示狀態的 agent 樹，右邊是所選 agent 的畫面，所有操作提示都放在方框邊緣。](/img/tui-overview.svg)

在 TUI 裡按 `⏎`（或按兩下該列）就能 attach 到任一終端機。你可以在最上層（`n`）
或所選 agent 底下（`c`）建立 worker、回答 agent 交給你的提示、留言，以及執行任何 pairmux 指令。
破壞性操作會先詢問。所有操作執行的子指令都和 agent 使用的一樣，因此 TUI 完全遵循 CLI 的規則。
完整按鍵表、滑鼠操作和各個檢視畫面的介紹，請看 [TUI 指南](./tui.md)。

## 協調工作的範例 {#a-coordinator-recipe}

```bash
# 從自己的終端機把工作交給 lead，並允許它使用 pairmux worker。
pairmux new --name lead --size 160x200 -- claude
pairmux peek lead --screen
pairmux ask lead "Use pairmux workers for the /users API and web view. Verify both changes." --timeout 30m
```

在 `lead` 裡，從同一份工作樹的兩個不同目錄各啟動一個負責實作的 worker，
再從儲存庫根目錄啟動第三個 worker，讓它只做審查，不修改檔案。
交付工作前，逐一查看各終端機的畫面，確認用的是預期的模型、已經登入，而且輸入框已就緒。

```bash
pairmux new --name api --cwd ./services/api --size 160x200 -- codex
pairmux new --name web --cwd ./web --size 160x200 -- agy
pairmux new --name review --size 160x200 -- claude
pairmux peek api --screen
pairmux peek web --screen
pairmux peek review --screen
```

將以下內容存成 `brief.md`。第一則訊息會告訴每個 worker 自己的終端機名稱，
所以一個檔案就能分派不同的工作。兩個 worker 修改程式碼時，負責審查的 worker 會讀取
已提交的版本，避免審查到改了一半的檔案。

```text
Use your terminal name to pick one job. Do not commit.
api   Implement GET /users in services/api. An empty result must be a JSON array.
web   Build the users view in web. Show an empty state when the array is empty.
review   Read the API and client at HEAD with git show. Identify one failure case
         for each implementer. Label findings api and web. Do not edit files.
Implementers, stay in your directory. Run the affected tests and give the results.
```

```bash
pairmux --json tell api,web,review --file brief.md
# 確認三列都顯示 delivered 或 sent 後，再開始等待
pairmux --json wait api,web,review --turn --all --timeout 30m
```

即使發生錯誤，也請讀完 `results` 裡的三筆結果。假設 `review` 已經回答，`web` 停下來等候核准，
而 `api` 還在工作，回應就會指出 `web` 的狀態是 `blocked`。請保留審查結果，並在授權範圍內處理
權限提示。做出決定後，用 `wait web --turn` 繼續等。最外層的 `next` 也會列出只等 `api` 的指令。
不要因為少了一個回答，就把工作說明重送給所有 worker。

假設審查時發現，API 會把 nil slice 序列化成 `null`，而用戶端重新整理後仍會顯示一筆舊資料。
請先逐一確認這兩個問題，再分別交給負責實作的 worker 處理，並收齊新的回答。

```bash
pairmux tell api "Review found a nil slice can encode as null. Return [] and test the response body."
pairmux tell web "Review found stale rows after refresh. Test a populated list followed by [] and fix it."
# 確認兩則訊息都已送出後，再開始等待。
pairmux wait api,web --turn --all --timeout 30m
```

回報前，請檢查修改過的檔案和測試結果。若使用的版本還不支援 `--all`，請分別用 `tell`
交付工作給每個 worker，再用 `wait api,web --turn` 收取第一個回答，然後依照 `next`
的提示等另一個 worker 回答。

`api` 這個 worker 可以用自己的 shell 終端機跑測試，再把結果寫進給 `lead` 的最後一則訊息。
lead 也能直接用 `pairmux peek api/tests` 查看協助測試的終端機。

```bash
# 在 api 裡
pairmux new --name tests
pairmux run tests "go test ./..." --timeout 30s
```

如果 `web` 顯示 `hooks: none` 或沒有 `agent` 欄位，`wait --turn` 就會改等畫面連續兩秒沒變化。
記得檢查畫面，因為等候輸入的 worker 也可能安靜無聲。要調整間隔並查看哪些地方有變化，
請在 `lead` 裡執行以下指令。

```bash
pairmux wait web --stable 1500 --timeout 600s
pairmux peek web --diff
```

`peek --diff`（v1.8.0+）會記住每個呼叫端上次看到的畫面。在 pairmux 終端機內執行的 agent
會自動以所在的終端機區分，因此別的 agent 查看 `web` 時，不會用掉 lead 下次要看的 `web` 差異。
在 pairmux 終端機外共用同一個終端機的 agent，請用 `--as` 區分。

如果希望 agent 用這種方式啟動子 agent，取代原本工具內建的子 agent，請明確告訴它。
詳見[子 agent 樹（按需啟用）](./subagent-tree.md)。
