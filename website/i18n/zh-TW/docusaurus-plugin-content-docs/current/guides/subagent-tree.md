---
title: 子 agent 樹（按需啟用）
description: "你可以要求 coding agent 用 pairmux 終端機執行子 agent，取代內建的子 agent。樹的深度不限，每個節點都是可以 attach 的實際 CLI。"
---

# 子 agent 樹（按需啟用）

Claude Code 這類 coding agent 有自己的子 agent 機制（Task／Agent 工具），通常只有一層，
子 agent 不能再啟動自己的子 agent。用 pairmux 時，每個子 agent 都是在獨立的終端機裡
執行完整的 agent CLI（`claude`、`codex` 等），因此任何節點都能再往下開一層，
工作需要幾層就開幾層。

**這項功能預設不啟用。** pairmux skill 會讓 agent 繼續使用原本工具內建的子 agent。
只有你明確要求時，agent 才會改用 pairmux 樹。你可以這樣說：

> 用 pairmux 建立有上下層關係的子 agent。

> 請用 pairmux 分層管理子 agent。

## 可以做到哪些事 {#what-you-get}

- **往下分層。** 子 agent 也能用同樣的方式啟動自己的子 agent。`pairmux ls --tree` 會全部列出來（`api`、`api/tests`、`web` 等）。
- **隨時進入真正的終端機。** 用 `pairmux attach` 或 [TUI](./tui.md) 進入任何節點，觀看、接手，再交還控制權。
- **由上往下控制。** 上層能交付工作並讀取子 agent 的回答。子 agent 可以用 `pairmux report` 主動回報進度，但無法操作上一層或同層的其他 agent（`E_SCOPE`）。請看 [Agent 階層](./agent-hierarchy.md)。

## 上層 agent 的工作流程 {#the-parents-loop}

在 v1.12.0+，先檢查每次 `new` 回應裡的 `agent.hooks`。如果是 `active`，
[`ask`](cli-reference.md#ask)（英文）會回傳子 agent 的最後一則訊息。同層的子 agent 要分開編輯不同的目錄或檔案。
請把 `<model-id>` 換成你要給各個子 agent 用的模型。

```bash
# 每個子 agent 各用一個加高的終端機（tmux 需 v1.11.0+），並明確指定模型
pairmux new --name api --cwd ./services/api --size 160x200 -- claude --model "<model-id>"
pairmux new --name web --cwd ./web --size 160x200 -- codex --model "<model-id>"
pairmux peek api --screen   # 已顯示輸入提示，橫幅列出預期的模型，沒有待處理的對話框
pairmux peek web --screen

# 允許 api 把測試交給下一層，並請它提供依據。
pairmux ask api "Implement GET /users. You may ask a pairmux child to test it. Check the results and name the files you changed." --timeout 30m
```

從 `output` 讀取回答。第一則訊息會請 worker 用 `DONE`、`BLOCKED` 或 `QUESTION` 開頭。
`turn-end` 表示 agent 已經回答完畢。關閉子 agent 前，請先檢查檔案差異和測試結果。
`pairmux kill api` 也會結束 `api` 底下所有協助工作的終端機。

Claude Code worker 需要 2.1.76 以上版本才能用回合 hook。它會透過 `--plugin-dir`
從終端機的狀態目錄載入外掛。原有的 `--settings` 和外掛旗標都會保留，
worker 重新啟動後仍能再讀取啟動工具的設定。

在 `api` 裡，子 agent 可以把測試交給再下一層的 agent。它自己執行 `pairmux new`
就會開啟下一層。上層能看到 `api/tests`，並用 `pairmux peek api/tests --screen` 查看畫面。

```bash
# 在 api 裡，等端點就緒後執行
pairmux new --name tests --size 160x200 -- codex --model "<model-id>"
pairmux peek tests --screen
pairmux ask tests "Test GET /users with an empty database. Return the command and result."
```

## 和 worker 對話 {#talking-to-a-worker}

一個負責協調的 agent 和兩個 worker 可以同時工作。等 `a` 和 `b` 都準備好，負責協調的
agent 先用 [`tell`](cli-reference.md#tell)（英文）分別交付兩項工作，再開始等待。

```bash
pairmux tell a "Review GET /users for missing permission checks. Do not edit files."
pairmux tell b "Review the empty-list tests and list missing cases. Do not edit files."
pairmux wait a,b --turn --timeout 30m
```

逐一檢查送達結果。若收到 `pasted`，請用 `peek NAME --screen` 查看輸入框，因為 pairmux
還沒按 Enter。等待的結果會指出哪個 worker 最先回答或需要你決定。
如果 `a` 先回答，就用 `pairmux wait b --turn` 收取 `b` 的回答。下次輸入前再等 `a`，
會拿到同一個回答。收到 `blocked` 時，先看提示，超出上層權限的決定要交給人類。
收到 `timeout` 時，查看畫面後繼續等，不要重送工作。

要等兩個 worker 都回答，請用 `pairmux wait a,b --turn --all --timeout 30m`。
要交付相同的工作，請用 `pairmux tell a,b --file brief.md`，也可以用
`pairmux ask a,b "Find missing tests"` 一次送出工作並收齊回答。
即使有訊息未能送達，也請查看 `results` 裡的每筆結果。
遇到權限提示、回合失敗或窗格結束時，等待會提前結束。
無論是提前結束還是逾時，建議的等待指令都只會包含狀態為 `waiting` 的終端機。
請看[兩個 worker 負責實作、一個負責審查的範例](./agent-hierarchy.md#a-coordinator-recipe)。

在 Unix 上直接啟動 Codex 0.177.3+ 並啟用[原生 hook](cli-reference.md#agent-hooks)（英文），就能確認訊息是否送達，並收到權限提示。
核准後會繼續這個回合，拒絕或按 Esc 則以 `turn-failed` 結束並附上中斷通知。
舊版和 Windows 只能透過 `notify` 收到回合結束通知，所以遇到權限提示時，看起來可能像是逾時。
若 Codex 顯示 **Hooks need review**，請選 **Continue without trusting**。你仍會收到回合結束通知。
設定 `PAIRMUX_CODEX_HOOKS=notify`，之後啟動時就會略過原生 hook。

worker 要主動回報時，在裡面用 `pairmux report "…"`，上層則用 `pairmux wait a,b --note`。
要監看所有終端機，用 `pairmux events --tree --wait --timeout 30m`。
加上 `--status awaiting-input,dead`，就能專注在終端機出現提示或結束的時刻。

### 沒有 hook 的 worker {#workers-without-hooks}

`agent.hooks` 是 `none` 或 pairmux 無法辨識 CLI 時，`wait --turn` 會等到畫面連續兩秒沒變化，
`ask` 會回傳當時的畫面。工具可能在回合中途暫停，記得確認畫面內容。
要用不同的時間間隔，或只看有變化的部分，請用以下 v1.8.0+ 的指令。

```bash
pairmux wait api --stable 1500 --timeout 600s   # 畫面文字已連續 1.5 秒沒變化
pairmux peek api --diff                          # 第一次看完整畫面，之後只看有變化的列
```

還在工作的子 agent 通常會顯示旋轉圖示或計時器，`--stable` 因此不會觸發，這是預期行為。
如果介面上有一列在閒置時也會變化，可以排除它（`--ignore-rows -1`、`--ignore '[0-9]+'`）。
請看[全螢幕程式](./interactive-programs.md#full-screen-programs-wait---stable-and-peek---diff)。

## 整理繼承的環境變數 {#environment-hygiene}

子 agent 會繼承建立它的行程的環境。包裝程式和代理工具（例如 `alc`）會匯出
`ANTHROPIC_BASE_URL`、`ANTHROPIC_MODEL` 等變數，可能讓子 agent 在你沒察覺的情況下
改用別的模型或端點。請明確指定模型，清掉不想沿用的變數
（`--cmd "env -u ANTHROPIC_BASE_URL -u ANTHROPIC_MODEL claude --model '<model-id>'"`），
再問子 agent 用的是哪個模型，或在 shell 終端機只列出變數名稱來確認，別列出值。

```bash
pairmux new --name envcheck
pairmux run envcheck "env | cut -d= -f1 | grep '^ANTHROPIC_'; printenv ANTHROPIC_BASE_URL" --timeout 10s
pairmux kill envcheck
```

:::note 在 tmux 上使用 pairmux 1.5.1 及更早版本

舊版的新終端機會取得 tmux 伺服器的全域環境，來源是最早啟動伺服器的行程
（例如先前的 `alc --codex claude` 工作階段），因此可能和呼叫端目前的環境不同。
pairmux 1.6.0 已修正這個問題。舊版請檢查並清除過期變數，或等伺服器上沒有工作在跑時
重新啟動伺服器（`kill-server` 會結束該通訊端上的所有終端機）。

```bash
tmux -L pairmux show-environment -g | cut -d= -f1 | grep '^ANTHROPIC_'
tmux -L pairmux set-environment -g -u ANTHROPIC_BASE_URL
```

:::
