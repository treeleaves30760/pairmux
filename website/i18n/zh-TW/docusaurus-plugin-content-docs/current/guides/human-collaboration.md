---
title: 與人類協作
description: "即時查看 agent 的 pairmux 終端機，用 attach 接手，親自回答機密提示，再留言把控制權交還給 agent。"
---

# 與人類協作

pairmux 終端機用的都是真正的 PTY，窗格由 tmux 或 pairmux 內建伺服器管理。
人類可以隨時查看、接手，完成 agent 做不到或不該做的操作，再把同一個仍在執行的工作階段交還給它。
交還控制權時要明確**留言**，單純 attach 或 detach 並沒有這個意思。

## 給人類用的三個指令 {#the-three-human-commands}

- **`pairmux watch`** 開啟即時儀表板，列出每個終端機的狀態、誰持有鎖、目前的指令和上次活動時間。
  等待輸入的列會標上 `!!`，已結束的列會標上 `xx`。從 v1.12.0 起，coding agent 停在權限提示時
  也會標示，列尾會出現 `[claude blocked]`。按 `Ctrl-C` 離開。
- **`pairmux attach [name]`** 從互動式終端機進入執行中的窗格。兩種後端都能用 `Ctrl-b d` detach。
  stdin 或 stdout 只要有一個不是互動式終端機，指令就會拒絕執行。開啟的畫面依[後端](../concepts.md#terminal-backends)而定。
  - **tmux** 會開啟 tmux 用戶端，切到 `name`。用 tmux 設定的按鍵組合 detach（預設 `Ctrl-b d`）。
    無法在 tmux 裡再開一層。若你已在 tmux 裡，請先 detach 回到外層 shell，或另開終端機再執行
    `attach`，因為 `switch-client` 無法跨到 pairmux 另外命名的通訊端。在 tmux 上用
    `new --size`（v1.11.0+）建立的終端機會在最後一個用戶端離開後恢復原來的大小。
  - **內建後端**會讓你的終端機直接連到窗格，沒有工作階段或視窗清單，也沒有狀態列。
    它會使用替代畫面，保留你自己的捲動紀錄。按 `Ctrl-b ?` 查看[說明](#keys-while-attached)，按 `Ctrl-b d` detach。
    沒指定名稱時會開啟唯一還在執行的終端機（有好幾個時會回傳 `E_BAD_ARGS` 並列出名稱）。
    在 tmux 裡也能用，但不能讓窗格連到自己。連線期間窗格會配合你的終端機大小，
    有多人連線時以最近一次 attach 或調整大小為準。最後一個人 detach 後，窗格會恢復自己的大小
    （`new --size`，預設 220x50）。detach 時會印出
    `[detached from NAME] tell the agent what you did: pairmux note NAME "..."`。
    若程式在連線期間結束，看到的則是程式的結束訊息。
  - **`--ignore-size`**（v1.9.0+）讓你查看時不改變終端機大小。其他人可以繼續用完整大小操作，
    或讓 agent 保有寬螢幕，你則從另一個較小的視窗查看。你會從終端機左上角開始看到自己視窗放得下的內容，
    視窗太小會裁切，太大則補空白。輸入和 detach 都照常。tmux 使用 `attach-session -f ignore-size`，
    只有在另有人沒加這個選項連線時，才會忽略你的視窗大小。詳見 [attach](cli-reference.md#attach)（英文）。
  - **`--quiet`**（v1.9.0+）讓連線結束時不印出任何訊息，方便包裝 `attach` 的腳本自行顯示訊息。
  - **`--stream`**（v1.10.0+，內建後端）適合包裝 `attach` 並處理輸出的程式，例如遮蔽機密資訊的過濾器。
    除了一個同步影格之外，收到的都是程式原樣寫出的輸出，不會用重畫的畫面取代，也沒有前置鍵。
    詳見 [attach](cli-reference.md#attach)（英文）。
- **`pairmux note <name> [text...]`** 附加一則不含機密資訊的留言。在互動式終端機省略文字時，
  會提示你輸入一行。`run` 和 `peek` 會在 `notes` 列出未讀留言。
  `wait --human` 收到留言會回傳 `status: human-done`，把留言放在 `output`。
- **訂閱指令結果。** 不論是誰啟動的指令，`wait --done` 都會等終端機裡的指令完成，再回報
  `exit_code`。可以有任意數量的 agent 同時等待。若 `run` 回傳 `running` 後，還沒有人開始等，
  指令就已完成，等待會立即回報結果（不含 `duration_ms`）並記下指令已結束，
  所以下一次 `wait --done` 會等下一個指令。

```bash
pairmux watch
```

```text
pairmux watch — 15:15:04 — socket pairmux  (Ctrl-C to quit)

   NAME       STATUS          MODE   LOCK   AGE  CMD
   build      running         hooks  22018  3s   sleep 8
!! review      awaiting-input  hooks  -      6s   printf 'Human approval [y/N] '; read answer
   dev        idle            hooks  -      1s   -
```

## attach 期間的按鍵 {#keys-while-attached}

在**內建後端**，按鍵提示會在四秒後或你第一次按鍵時消失。按 `Ctrl-b` 查看常用按鍵，
按 `Ctrl-b ?` 查看說明。在說明畫面按 `n` 留言、`s` 開啟工作階段管理員、`r` 重畫畫面，
或按 `d` detach。其他按鍵都會關閉說明。這些按鍵也可以直接接在 `Ctrl-b` 後面。
要送出 `Ctrl-b` 本身，請按 `Ctrl-b Ctrl-b`。

在 **tmux** 上，用狀態列顯示的前置鍵。依預設按鍵設定，`Ctrl-b ?` 會開啟 pairmux 選單。
選 `N` 留言、`d` detach、`?` 查看 tmux 的所有按鍵。如果你已經替 `?` 綁定其他功能，會保留你的設定。

例如回答完提示後，在內建後端按 `Ctrl-b n`，tmux 則按 `Ctrl-b ? N`。
輸入 `Signed in. Please continue.` 再按 Enter。你還沒 detach，agent 就能立刻看到留言。
輸入空白行可取消。終端機紀錄會保留留言，請不要寫入機密資訊。
`--quiet`、`--stream` 和 `PAIRMUX_ATTACH_HINT` 的說明請看 [attach](cli-reference.md#attach)（英文）。

## 交接流程 {#the-handoff-story}

你可以用下面這個無害的核准提示走一遍流程。agent 不會替使用者回答。
它會請人類接手，等人類在窗格裡作答，再從留言得知控制權已經交回來了。

**1. Agent 建立終端機，遇到必須由人類決定的提示。**

```bash
pairmux --json new --name review
pairmux --json run review 'printf "Human approval required [y/N] "; read answer; printf "answer=%s\n" "$answer"'
```

```json
{"schema":"pairmux.v1","ok":true,"status":"awaiting-input","terminal":"review","mode":"hooks","output":"Human approval required [y/N] ","next":["pairmux send review --text <answer> --enter"]}
```

範例顯示 `mode: hooks`。換用其他支援的 shell 時，可能會回報 `mode: sentinel`，交接狀態都一樣。

CLI 會說明可以怎麼送出輸入，但 agent 的授權政策規定這件事必須由人類決定。

**2. Agent 交給人類並停下來等候**，同時發出桌面通知。

```bash
pairmux --json wait review --human --notify --timeout 5m
```

`--notify` 在 macOS 上用 `osascript`、Linux 上用 `notify-send`、Windows 上用 Windows PowerShell，
不保證一定送達。從 v1.8.0 起，只要設定好，也會推播到手機或聊天室，請看[離開座位時的推播](#reach-me-when-im-away)。
v1.7.0 和更早的版本，`--notify` 只能發桌面通知。`wait --human` 在收到留言、
沒有留言但交接已完成（見下文）、窗格結束或到達期限時回傳，預設逾時為 300 秒。
`status: timeout` 表示人還沒來。`next` 會建議再做一次相同的等待，保留條件，
把等待時間加倍且至少等 300 秒。如果原本沒加 `--notify`，也會替你加上，因為人還沒來。
請照著提示繼續等，不要用 sleep 或擅自行動。

**3. 人類接手，回答提示，detach，再留下一則不含機密資訊的留言。**

```bash
pairmux attach review # 在窗格裡輸入 y，再按 Ctrl-b d 離開
pairmux --json note review "approved; entered y and detached"
```

第 1 步的 `run` 用的是 POSIX shell 語法。在 Windows PowerShell 終端機（Windows 預設）請改用
`Read-Host` 顯示提示，交接、attach 和留言的步驟都一樣。

**4. 留言寫入後，agent 的 `wait` 在下一次輪詢時回傳。**

```json
{"schema":"pairmux.v1","ok":true,"status":"human-done","terminal":"review","mode":"hooks","output":"approved; entered y and detached","next":["pairmux peek review"]}
```

**5. Agent 依照 `next` 繼續工作。**

```bash
pairmux --json peek review
```

## 離開座位時的推播 {#reach-me-when-im-away}

*適用於 v1.8.0+。* 桌面通知要人在電腦前才有用。你只要設定一次推播目的地，
之後每次 `wait --notify` 都會多送一份到那裡。以 [ntfy](https://ntfy.sh) 為例，請在手機 app 裡訂閱同一個主題。
主題名稱要夠長、讓人猜不到，知道名稱的任何人都能讀取訊息。

```bash
pairmux notify add             # 貼上 https://ntfy.sh/<your-unguessable-topic> 再按 Enter
pairmux notify test            # 手機應該會震動
pairmux notify                 # 查看目前設定（憑證已遮蔽）
```

`notify add` 從 stdin 讀取目的地，避免留在 shell 歷史紀錄裡，並寫入
`~/.config/pairmux/notify.conf`（設定目錄為 `$XDG_CONFIG_HOME/pairmux/`，Windows 則為
`%AppData%\pairmux\`）。macOS 和 Linux 上建立檔案時只允許擁有者存取（權限 `0600`），
Windows 則繼承使用者設定檔目錄的存取控制清單。Slack、Discord 和 Telegram webhook、Bark、
通用 JSON webhook 和 `cmd <command line>` 都用相同方式設定。能寫成腳本的操作都行，
像是寄信、傳訊息到呼叫器或觸發居家自動化。各種格式請看 [CLI 參考](cli-reference.md#notify-v180)（英文）。

之所以用檔案保存設定，是因為 `wait --notify` 跑在 *agent 的行程*裡。
從 IDE、桌面應用程式或 MCP 主機啟動的 agent 看不到你在 shell 的 `~/.zshrc` 裡匯出的環境變數。
pairmux 終端機裡的子 agent 確實會繼承建立終端機者的環境，但最上層沒帶進來的變數，
底下也拿不到。每個以你的身分執行的 pairmux 行程都會讀取這份檔案。
各行程若有設定 `PAIRMUX_NOTIFY`（目的地以空白分隔）或 `PAIRMUX_NOTIFY_CMD`，
就會覆寫檔案設定。`PAIRMUX_NOTIFY=off` 會關閉桌面以外的推播。

**會送出什麼。** 訊息會用你從樹的最上層 attach 時指定的終端機名稱
（不論等候的 agent 在哪一層，子 agent 的終端機都會寫成 `worker/tests`），
附上專案名稱、你的主機名稱和 attach 指令。專案名稱取自建立終端機時所在目錄的最後一段，
讓你分得出這份工作副本裡的 `review` 和另一份裡的 `review`。

```text
pairmux: worker/tests (shop-api) needs you
Terminal worker/tests (shop-api) on devbox needs you.
Attach: pairmux attach worker/tests
```

一次等多個終端機時，每個終端機各佔一行，附上各自的專案名稱。比這項功能更早的 pairmux
建立終端機時沒記下目錄，就不會列出專案。通知絕不包含終端機輸出、提示文字或完整路徑。
訊息會離開這台機器，密碼提示周圍的畫面則可能有絕不能外傳的內容。需要看的資訊等你 attach 就能看到。
沒有省略專案名稱的選項。想自訂訊息時，請用 `cmd` 目的地，從 `PAIRMUX_NOTIFY_*` 變數組合訊息。

**Agent 會知道什麼。** 等待結束時回傳的 envelope 會包含 `notified`，每次傳送各一筆，
目的地只顯示類型和主機。

```json
"notified":[{"target":"desktop","status":"sent"},{"target":"ntfy https://ntfy.sh","status":"sent"}]
```

推播失敗會回報 `failed`，不會讓等待失敗或延遲。等待期間會在背景送出推播，每次最多 5 秒，不重試。
等待逾時後的 `next` 一定包含 `--notify`，第一次沒加也會補上，所以每次重試都會通知你。
同一個終端機在上次推播後 60 秒內再次推播，會標為 `skipped`，避免 agent 一再短暫等待，
讓你的手機接連收到一堆通知。

只有你能新增目的地。`notify add` 在 agent 的執行環境裡會拒絕操作，包括 pairmux 終端機內，
以及 agent CLI 啟動的 shell（`CLAUDECODE`、`CODEX_SANDBOX`、`GEMINI_CLI`、`OPENCODE`）。
這是因為 agent 選的目的地可能是它自己的 webhook，或日後會在你其他工作階段執行的 `cmd` 指令。
agent 仍可執行 `pairmux notify` 和 `pairmux notify test`。這項防護措施適用於願意配合的 agent，
並不構成安全邊界。檔案屬於你，任何以你的身分執行的程式都能修改。

Webhook 網址和機器人權杖都是憑證。pairmux 絕不印出完整內容（envelope、`doctor` 和錯誤訊息
只顯示通訊協定和主機），也不會放到指令列上。不過 agent 看得到這些憑證，
因為它以你的身分執行，可以讀取檔案和自己的環境變數。

## 機密提示 {#secret-prompts}

pairmux 辨認出機密提示時，會從建議的下一步移除 `send`，改為建議交給人類。
這類提示包括密碼、通關密語、通行碼、PIN、一次性密碼與驗證碼、API 金鑰、權杖和不同語系的 sudo 密碼提示。
偵測有可能遺漏。如果你知道程式在等憑證，即使狀態一直停在 `running`、沒有被判定為機密提示，
也應該交給人類。

```json
{"schema":"pairmux.v1","ok":true,"status":"awaiting-input","terminal":"login","mode":"hooks","output":"Password: ","next":["do NOT guess or type secrets","pairmux wait login --human --notify   # hand off to the human"]}
```

這些指示只是引導，pairmux 沒有提供憑證保管庫或輸入防火牆。agent 絕不能把機密資訊放進
`send`、`note`、指令列引數或終端機紀錄的搜尋條件裡。pairmux 會擷取窗格輸出。
要求密碼的程式通常會關閉終端機回顯，如果程式把鍵入的內容顯示出來，就可能寫進紀錄。
人類輸入真正的機密資訊之前，務必先確認提示會隱藏輸入內容。

在 macOS／Linux 上，只要提示關閉回顯，無論用詞都會歸類為機密提示。在 Windows 上，
pairmux 會讀取虛擬主控台的輸入模式。整行讀取且關閉回顯時，也會做相同判斷。
許多 Windows 工具逐鍵讀取（Win32-OpenSSH、Go 的 `x/term`、Python 的 `getpass`、
PowerShell 的 `Read-Host -AsSecureString`），輸入模式無法顯示這一點，必須依靠提示用詞判斷
（PowerShell 的 `Read-Host -AsSecureString -Prompt Password` 會顯示 `Password: `）。
若你的工具詢問憑證的用詞不同，可用 `PAIRMUX_SECRET_PROMPT_RE` 擴充。
升級前建立的終端機，以及設了 `PAIRMUX_CONSOLE_PROBE=0` 的執行環境，都只靠用詞判斷。

### 安全地演練機密提示交接 {#rehearse-a-secret-handoff-safely}

這個範例先建立終端機，再用一次性的測試值演練。模擬程式讀取輸入前會先關閉終端機回顯（POSIX shell）。

```bash
# 終端機 A：建立終端機，讓程式顯示提示。
pairmux --json new --name handoff
pairmux --json run handoff "sh -c 'printf \"Password: \"; stty -echo; IFS= read -r secret; stty echo; printf \"\\ninput received\\n\"'"

# run 回報 awaiting-input 後，交給人類並停下來等待。
pairmux --json wait handoff --human --notify --timeout 5m
```

Windows PowerShell 終端機裡沒有 `sh` 和 `stty`。請改用 `Read-Host` 詢問並遮蔽輸入的內容。
它會逐鍵讀取，所以 pairmux 是靠 `Password:` 這個用詞辨認提示。外面的單引號能避免呼叫端的 shell
展開 `$p`。

```powershell
pairmux --json run handoff '$p = Read-Host -AsSecureString -Prompt Password; echo done'
```

在第二個互動式終端機（使用 tmux 後端時，必須在現有 tmux 用戶端之外）執行
`pairmux attach handoff`，輸入 `demo-only` 之類用完就丟的值，按 Enter，再按 `Ctrl-b d` detach。
內建後端接著會印出 `[detached from handoff] tell the agent what you did: pairmux note handoff "..."`。
留一則訊息：

```bash
pairmux --json note handoff "demo input completed"
```

終端機 A 的等待會回傳 `human-done` 和這段文字。即使沒有留言，回答提示後也會結束等待
（請看[人類沒有留言時](#when-the-human-leaves-no-note)）。最後用 `pairmux --json kill handoff` 清理。
演練時絕不要輸入真正的機密資訊，也絕不要請 agent 猜。

## 雙方都能留言 {#notes-flow-both-ways}

留言提供另一條溝通管道，交接以外也能用。人類或其他 agent 隨時可以留言補充背景資訊。

```bash
pairmux --json new --name build
pairmux --json note build "reviewed the failure; retry the local fixture"
pairmux --json peek build
```

`peek` 的回應會把留言放在 `notes` 裡。這裡只列出相關欄位，
完整回應還有一般的 `pairmux.v1` 欄位，也可能包含 shell 輸出。

```json
{"status":"idle","notes":["reviewed the failure; retry the local fixture"]}
```

`ls` 會在有未讀留言的終端機旁顯示 `[notes:N]`，方便人類看出哪些留言還在等人處理。

:::note
### 人類沒有留言時 {#when-the-human-leaves-no-note}

人類回答完提示就離開，可能完全沒留下事件紀錄。attach 是直接操作執行中的終端機，
在窗格裡打字也不算事件。因此 `wait --human` 一看到終端機又有動靜就會回傳
`status: running`，`next` 則建議用 `wait --done` 繼續追蹤到指令完成。
這樣區分是有意的。人類在第 2 秒輸入密碼後，接下來的資料移轉可能得跑 5 分鐘，
agent 在第 2 秒就可以繼續工作，不必等到第 5 分鐘。
如果回答之後指令沒印出任何東西就結束，或指令早已結束，則回傳 `status: done` 和 `exit_code`。
密碼錯誤而再次出現提示時會繼續等，因為終端機仍在等待輸入。

晚一點開始等也沒關係。交給人類後可以先做別的事。若指令已經完成，下次 `wait --human` 會立刻回傳。
完成事件和留言不同，只會回報一次。回報結果的那次等待會記下指令已結束，
之後再呼叫 `wait --human` 或 `wait --done` 就不會重複回傳。

以上兩種結果都不含 `output`。那一段剛好是人類輸入內容的地方，交接就是為了不讓 agent 看到。
agent 只會知道發生了什麼事和結束碼，需要更多資訊再用 `peek`。
要讓 agent 知道你*做了什麼*，還是得用 `note`。

若已有未讀留言，`wait --human` 也會立刻回傳。`peek` 和 `wait` 都只讀取，不會把留言標成已讀，
所以再呼叫 `wait --human` 可能收到同一則留言。要等 agent 真的操作終端機，才算回應了留言。
完成一次 `run` 或送出一次 `send` 都會留下紀錄，比這兩者中最近一次更早的留言就算已讀。

之所以把 `send` 也算進來，是因為長時間執行程式的終端機根本不會有指令完成。
若只有 `cmd_end` 能把留言標成已讀，反覆「給程式下指示，等它回覆」時，
從第二次等待起就會一直立刻拿到第一則留言，再也等不到新回覆。
:::

一般的 `wait --idle` 和 `wait --pattern` 不會把留言複製到 `notes`。
要讀這個欄位，請用 `peek`／`run`。如果等的就是留言，請用 `wait --human`，
它會把留言放在 `output`，而非 `notes`。

## Agent 什麼時候該等人類 {#when-the-agent-should-wait-for-the-human}

人類正在窗格裡打字時，agent 不該搶著操作。一旦啟動交接，agent 就應該用 `wait --human` 等待，
不要執行 `run` 或反覆 `send`。有人連線時，`send` 會提出警告。
單純 attach 是即時操作終端機，不會產生事件，所以機器能辨認的交還訊號是留言，光是 detach 並不夠。

## 從不顯示提示的指令 {#commands-that-never-prompt}

要靠交接處理，程式得先開口問。強制推送或 `terraform destroy` 什麼都不問就會執行。
若要 pairmux 在鍵入之前先暫緩這些指令，請設定[核准政策](./approval-policy.md)。
agent 一樣用 `wait --human` 等待，你則用 `pairmux approve` 或 `pairmux deny` 回答。
