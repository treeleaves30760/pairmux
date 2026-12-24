---
title: 互動式程式
description: "用 pairmux 操作 REPL、分頁器和 [y/N] 提示。了解如何偵測 awaiting-input、送出文字和按鍵有什麼不同，以及為什麼 agent 絕不能猜機密資訊。"
---

# 互動式程式

有些程式會停下來等你輸入，例如出現 `[y/N]` 確認提示、進入 Python REPL、開啟分頁器或詢問密碼。
輸出靜止 800 毫秒後，pairmux 會辨認常見的提示格式，告訴操作終端機的 agent 接下來該怎麼做。
pairmux 絕不自動回答提示。

## awaiting-input {#awaiting-input}

先開一個 shell 終端機，再執行一個無害的確認指令。最後一個非空白行符合已知的提示格式，
而且持續沒有新輸出時，狀態會從 `running` 進一步判定為 `awaiting-input`。

```bash
pairmux --json new --name confirm
pairmux --json run confirm 'printf "Continue? [y/N] "; read answer; printf "answer=%s\n" "$answer"'
```

```json
{"schema":"pairmux.v1","ok":true,"status":"awaiting-input","terminal":"confirm","mode":"hooks","output":"Continue? [y/N] ","next":["pairmux send confirm --text <answer> --enter"]}
```

JSON 範例用的是 hooks 模式的 shell。終端機也可能回報 `mode: sentinel`，
這一頁介紹的提示偵測和狀態處理都一樣。

用 `send` 回答一次。它只負責寫入，不等程式處理完就會回傳，所以讀取結果前要先用 `wait` 等待。

```bash
pairmux --json send confirm --text y --enter
```

```json
{"schema":"pairmux.v1","ok":true,"status":"sent","terminal":"confirm","mode":"hooks","next":["a command is running; sent input goes to it","pairmux peek confirm"]}
```

```bash
pairmux --json wait confirm --idle 800
pairmux --json peek confirm
```

`wait --idle` 可能回傳 `idle`、`awaiting-input`、`dead` 或 `timeout`。
請檢查 `status`，不要以為回答後指令就一定結束了。

pairmux 認得 `[y/N]`／`[y/N/a]`、`(yes/no)`、機密提示（`password:`、`PIN:`、MFA 和驗證碼、
API 金鑰、不同語系的 sudo 密碼提示）、分頁器（`--More--`、`(END)`、單獨一個 `:`）
以及「press any key」。它只會回報狀態，**絕不自動作答**。

**偵測可能有遺漏，主要支援英文和常見語系**。用詞特殊、其他語系，或是 pinentry 這類全螢幕對話框，
都可能不符合規則而漏掉，終端機會一直顯示 `running`。如果你知道某個指令需要憑證，
但它停在 `running` 沒有動靜，就該考慮交給人類（先用 `peek --screen`，再用 `wait --human --notify`）。
環境變數 `PAIRMUX_SECRET_PROMPT_RE` 能在內建偵測規則之外加入自訂的 RE2 規則，
不會取代原有規則。`pairmux doctor` 會回報這個規則能否編譯。

### Windows 上的提示 {#prompts-on-windows}

在 macOS 和 Linux 上，pairmux 也會讀取窗格的終端機狀態。讀取一整行時關閉回顯，
正是 `getpass()` 的做法，所以這種提示無論用詞都會歸類為機密提示。
Windows 沒有 tty，但 pairmux 會透過短暫執行的隱藏輔助程式讀取虛擬主控台的輸入模式
（`pairmux __console-probe`，結果快取約一秒）。整行輸入且關閉回顯時，也會做相同判斷。
許多 Windows 工具逐鍵讀取，不會呈現這種模式（Win32-OpenSSH、Go 的 `x/term`、Python 的
`getpass`、PowerShell 的 `Read-Host -AsSecureString`），這時要靠提示的用詞判斷。
PowerShell 的 `Read-Host -AsSecureString -Prompt Password` 會顯示 `Password: `，
可以從文字辨認。用詞不同的憑證提示需要設定 `PAIRMUX_SECRET_PROMPT_RE`，
或用前面提到的備用方式，先 `peek --screen` 再 `wait --human --notify`。
升級前建立的終端機，以及設了 `PAIRMUX_CONSOLE_PROBE=0` 的執行環境，都只靠用詞判斷。

## 絕不猜機密資訊 {#the-never-guess-secrets-rule}

如果辨認出的提示是在問**密碼、通關密語、通行碼、PIN、一次性密碼、驗證碼、API 金鑰或權杖**，
pairmux 就會歸類為機密提示。`next` 欄位會刻意省略 `send` 指令，改為引導 agent 交給人類。

```json
{"schema":"pairmux.v1","ok":true,"status":"awaiting-input","terminal":"login","mode":"hooks","output":"\nPassword: ","next":["do NOT guess or type secrets","pairmux wait login --human --notify   # hand off to the human"]}
```

:::danger 絕不要輸入或猜測機密資訊
這是 agent 要遵守的規則。CLI 沒有輸入防火牆，無法阻止有人手動執行 `send`。
agent 不得編造機密資訊、從輸出還原機密資訊、把機密資訊放進 CLI 引數或留言，也不能送進窗格。
請用 `pairmux wait <name> --human --notify` 交給人類，收到人類留言或交接自行完成時就會結束等待。
人類透過 `pairmux attach <name>` 進去作答，再按 `Ctrl-b d` detach（tmux 後端依 tmux 按鍵設定，
內建後端一律用 `Ctrl-b d`，要送出 `Ctrl-b` 本身則按 `Ctrl-b Ctrl-b`）。
完整流程請看[與人類協作](./human-collaboration.md)。
:::

pairmux 會擷取窗格輸出，沒有另外保管機密資訊的空間。詢問密碼的程式通常會關閉終端機回顯。
如果程式會回顯鍵入的內容，這些輸出就可能進入終端機紀錄。人類輸入真正的憑證前，
應先確認提示會隱藏輸入內容。

## 送出文字與按鍵 {#sending-input-text-vs-keys}

`send` 依序送出文字、按鍵，最後才是附加的 Enter。

- `--text S` 會原樣送出文字（tmux 後端使用 tmux 的 `send-keys -l`）。
  pairmux 不再把文字當成 shell 語法或按鍵名稱解讀。啟動 pairmux 的 shell 仍會展開自己的引數，
  所以需要時記得加引號。例如 `--text '$HOME'` 會原樣送出 `$HOME` 這五個字元。
- `--key K` 送出指定名稱的按鍵，可重複使用。有效的按鍵有
  `Enter Escape Tab Space Up Down Left Right Home End PPage NPage BSpace DC`、
  `F1` 到 `F12`、`C-a` 到 `C-z`、`M-a` 到 `M-z`，v1.16.0 起支援的
  `BTab`（Shift+Tab，在 Claude Code 裡用來切換權限模式）、`C-\`、`C-]`、`C-^`、`C-_`、
  `C-Space`，以及 v1.11.0 起支援的
  `WheelUp`／`WheelDown`。後兩者會送出一格滑鼠滾輪事件，適用於已啟用滑鼠事件回報的程式
  （請看[讀取 coding agent 的完整回合](#reading-a-coding-agents-whole-turn)）。
- `--enter` 在最後補一個 Enter。

```bash
pairmux send repl --text "print('hi')" --enter    # 輸入一行並執行
pairmux send app  --key C-c                        # 中斷（Ctrl-C）
pairmux send menu --key Down --key Down --key Enter # 在 TUI 裡移動
```

:::note
常見的錯誤是把一般字元當成按鍵。`--key q` 會被拒絕。要輸入字母請用 `--text q`，
或改用 `--key Enter` 這種有名稱的按鍵。錯誤提示也會這樣說明。
:::

## 操作分頁器 {#working-with-a-pager}

分頁器（`git log`、`less`）的最後一行會是 `--More--`／`(END)`／`:`，
狀態顯示為 `awaiting-input`。建立終端機、執行分頁器，最後送一次 `q` 離開。

```bash
pairmux --json new --name review
pairmux --json run review "LESS= less /etc/hosts"
pairmux --json send review --text q
pairmux --json wait review --idle 800
```

若想完全避開分頁器，建立終端機或在裡面執行指令時，就從來源停用（`git --no-pager log`、`PAGER=cat`）。

## 和 Python REPL 來回互動 {#python-repl-round-trip}

```bash
pairmux --json new --name repl --cmd "python3" # 回報 running，REPL 正在執行
pairmux --json send repl --text "2 + 2" --enter
pairmux --json wait repl --idle 800              # 下一次停在 >>> 提示時回傳
pairmux --json peek repl                         # 現在終端機紀錄裡已經有 "4"
pairmux --json send repl --text "exit()" --enter
pairmux --json wait repl --timeout 10s           # 觀察程式結束
```

在 Windows 上，直譯器通常叫 `python` 或 `py`，而非 `python3`。
`--cmd` 會透過終端機的 shell 執行（預設是 PowerShell 的 `-EncodedCommand`）。

已知要啟動 REPL、TUI 或常駐伺服器時，請用 `new --cmd`，接著依序
`send` → `wait` → `peek`。立刻 `peek` 可能趕在程式回應之前。
`--cmd` 終端機只要窗格還在，基本狀態就是 `running`，但 `wait --idle`
遇到可辨認且靜止的提示時，仍能回傳 `awaiting-input`。
最後一次等待期間若窗格結束，會回傳 `status: dead`。如果開始等之前 Python 就結束了，
則會回傳 `E_DEAD`。兩種情況下，`log` 和 `peek` 都還能讀取保留下來的終端機紀錄。
若 REPL 啟動前需要先在 shell 裡做些設定，請用 shell 終端機搭配 `run`。

## 全螢幕程式用 `wait --stable` 和 `peek --diff` {#full-screen-programs-wait---stable-and-peek---diff}

*適用於 v1.8.0+。* v1.7.0 和更早的版本，`wait` 沒有 `--stable`，`peek` 也沒有 `--diff`
（都會回傳 `E_BAD_ARGS: unknown flag`）。舊版可以用 `wait --idle`，或在等稍後會出現的文字時
用 `wait --pattern` 代替 `--stable`，並用 `peek --screen` 代替 `peek --diff`。
會在 `next` 裡建議 `--stable` 或 `--diff` 的已經是 v1.8.0 以上版本，
所以給你提示的 CLI 一定認得這些選項。

全螢幕程式（另一個 coding agent 的終端機介面、`htop`、編輯器）即使畫面看起來毫無變化，
仍可能持續寫入位元組，例如重畫相同的影格、更新狀態列、移動游標。
`wait --idle` 觀察的是位元組串流，可能一直等不到閒置。
`wait --pattern` 則不管畫面是重新繪製還是真的有新內容，只要符合就會回傳。
以下兩個工具直接看繪製完成的畫面。

```bash
pairmux --json send agent --text "Summarise the failing test" --enter
pairmux --json wait agent --stable 1500 --timeout 600s   # 畫面文字已有 1.5 秒沒變
pairmux --json peek agent --diff                          # 只看你上次查看以來有變動的列
```

`wait --stable MS` 會定期擷取畫面（擷取方式和 `peek --screen` 一樣）。
文字連續 `MS` 毫秒完全相同就回傳 `stable`，重畫相同內容不算變動。
從第一次取樣開始計時，所以即使畫面早已穩定，呼叫也至少要等 `MS` 毫秒。
判斷方式很單純，任何一列的任何字元改變都算。

- **轉圈的進度圖示或持續累計的執行時間，會讓畫面一直不穩定。** 這通常正是你要的效果，
  因為 agent 的介面就是這樣告訴你它還在工作。
- **程式閒置時仍會變動的列**（時鐘、token 計數器）必須明確排除。
  `--ignore-rows ROWS` 略過指定列（從上往下由 1 起算，負數從底部算起，例如 `-1`、`1..2,-3..-1`）。
  `--ignore RE` 會在比較前刪掉每一列裡所有符合的內容（`--ignore '[0-9]+'` 可忽略變動的數字）。
  pairmux 不會猜哪些列經常變動。如果遮掉重要的列，即使那一列還在變，`--stable` 也可能回傳。
- **游標的移動、顯示或隱藏，以及顏色都不算變動。** 擷取的只有文字，
  所以選取範圍的反白移動了，文字沒變，也不算變動。
- 每隔 `MS/5` 取樣一次（間隔介於 200 毫秒和 500 毫秒之間，再隨機增減 20%，
  避免進度圖示的週期剛好等於取樣間隔，看起來像沒動）。在兩次取樣之間出現又還原的變動不會被看到。

`--stable` 和其他條件搭配的方式和 `--pattern` 一樣。它會取代預設的閒置條件，
同時指定多個條件時以最先成立的為準（`--stable 1500 --pattern "error"`）。
也能同時等多個終端機（`wait a,b --stable 1500`），逾時後的 `next` 會建議再等一次，
連排除規則也會保留。每次取樣都要擷取一次畫面。tmux 後端會執行一個 `capture-pane` 行程
（`TestScreenSampleCost` 在 Apple 晶片的 Mac 上量到每次約 5 毫秒），
內建後端則向伺服器送一次請求（約 0.05 毫秒）。

`peek --diff` 會擷取畫面，和**同一個呼叫端**上次在這個終端機執行 `peek --diff` 的結果比較，
在一行摘要下方只列出有變動的列，並標上列號。

```text
changes since caller "default" looked 400ms ago, 50 rows: 1 row changed, 49 unchanged
 3|| line two
```

畫面捲動會當成一次捲動回報，不會說每一列都變了。只有在前後兩個畫面中都只出現一次的文字列
才能作為捲動的依據，至少得有兩列，而且用捲動解釋得通的列數必須比原地比較多。
像 vi 用來填空的 `~` 或方框兩側重複出現的列，都無法證明畫面有捲動，會按原來的位置回報是否有變化。

```text
changes since caller "default" looked 400ms ago, 50 rows: scrolled up 3 (rows 2-4 = previous rows 5-7), 4 rows changed, 46 unchanged
 5|| line 9
 6|| line 10
 7|| line 11
 8|/ working
```

第一次用 `--diff` 查看，或比較結果可能誤導你時，會回傳附有列號的完整畫面並說明原因。
這些情況包括畫面調整過大小或被清除、超過三分之二的內容變了、上次查看已超過 30 分鐘、
上次看的是之前同名的終端機，或讀不到上次的畫面。

```text
full screen, 50 rows (caller "default"): first --diff look; the next --diff shows only changes
 1|+-- fake agent --+
 2|| hello
...
10|+-- > input --+
(rows 11-50 blank)
```

上次的畫面會依呼叫端分開存在終端機狀態目錄（`peek/`，Unix 上檔案權限為 `0600`，
每個終端機最多 16 個呼叫端，每個畫面最多 256 KiB），`kill` 和 `prune` 會將它移除。
呼叫端的識別值依序取 `--as ID`、`PAIRMUX_PEEK_AS`（MCP 伺服器會為每個伺服器行程設一個）、
呼叫端所在的 pairmux 終端機，最後才用 `default`。兩個 agent 若都從 pairmux 終端機外面
操作同一個終端機，必須指定不同的 `--as` 值，否則不管上次是*哪一個*查看，
兩者看到的都只會是那次以來的變動。

## 讀取 coding agent 的完整回合 {#reading-a-coding-agents-whole-turn}

*適用於 v1.11.0+（內建後端從 v1.9.0 就支援 `--size`）。*
Claude Code、Codex、Gemini CLI、OpenCode、agy 這些 coding agent 的終端機介面都在替代畫面上執行，
沒有捲動紀錄。內容一旦捲出上方，`peek --screen` 就看不到了，只有程式自己能再把它顯示出來。
操作這些程式的 agent 可以用以下兩個方法。

**把畫面拉高。** 兩種後端都可以在啟動 agent 時指定 `--size`。

```bash
pairmux new --name worker --size 160x200 -- claude
```

有 200 列時，最近幾次來回對話還留在畫面上，`peek --screen` 就能完整回傳。
這些介面都把輸入框固定在最底下，畫面一高，上面就會多出一大段空白。
`peek --screen` 會把連續 6 列以上的空白縮成一行，原本上百行的空白就只佔一行。

```text
⏺ Here are the 80 items you asked for:
  …
  80. item eighty
… 104 blank rows …
╭──────────────────────────────────────────╮
│ >                                        │
╰──────────────────────────────────────────╯
```

沒人連線時，畫面會維持這個大小。有人 attach 時會配合對方的終端機大小，離開後又恢復成 160x200。

**往回捲動。** 如果某個回合已經捲出畫面，讓程式自己往回捲，再看一次。

```bash
pairmux send worker --key WheelUp --key WheelUp --key WheelUp
pairmux peek worker --screen
pairmux send worker --key WheelDown       # 或開始打字，回到底部
```

`WheelUp`／`WheelDown` 每次都會在畫面中央送出一格滾輪事件，採用程式要求的編碼
（目前所有 agent 介面都用 SGR）。沒啟用滑鼠事件回報的程式會把這個事件當成輸入的文字，
所以 pairmux 會拒絕送出（`E_BAD_ARGS`，完全不送），並提示改用分頁器和編輯器用來捲動的
`--key PPage`／`NPage`。`peek --screen` 自己也會提示。只要程式在替代畫面上，
`next` 就會附上適用的 `pairmux send NAME --key WheelUp`（或 `--key PPage`）指令。

## 從程式裡啟動另一個程式 {#running-a-program-for-another-program}

*適用於 v1.9.0+。* 有些程式會內嵌 pairmux，例如用啟動器執行 coding agent，
讓人類的終端機和另一個檢視器都能連上去。這類程式通常需要照指定的引數啟動程式、
事先決定畫面大小、自行提供環境，還得知道程式最後怎麼結束。`pairmux new` 支援這些功能，也可以一起用。

```bash
printf 'PATH=/usr/bin:/bin\0HOME=/home/me\0TERM=xterm-256color\0API_KEY=%s\0' "$KEY" |
  pairmux --json new --name agent --size 120x40 --env-stdin --bare --no-log -- my-agent --model x
```

- `-- my-agent --model x` 不經過 shell，直接用指定的 argv 啟動程式。
  引數中的空白、引號和開頭的 `--` 都會原樣傳入。
- `--size 120x40` 指定啟動時的大小，最後一個人 detach 時會恢復成這個大小
  （內建後端從 v1.9.0 起支援，tmux 從 v1.11.0 起支援）。
- `--env-stdin` 把 stdin 上以 NUL 分隔的各筆資料當成程式的環境，讓金鑰不會出現在 argv 或檔案裡。
  `--bare` 不加入 pairmux 自己的變數，讓程式的行為和在 pairmux 外執行時一樣。
  兩者合用時，環境就完全是你傳入的那幾筆資料。
- 用 `--bare` 時若想收到 [agent 回合事件](cli-reference.md#agent-hooks)（英文），請加上 `--agent-hooks`（v1.12.0+）。
  這個模式下 pairmux 只會加旗標，主程式指定的引數和引數指向的檔案都會保持原樣。
  Claude Code 2.1.76 以上版本透過 `--plugin-dir` 從終端機狀態目錄載入外掛，
  重新啟動時仍保留原本的 `--settings` 路徑。以 bare 模式啟動 agy 並自備 `--settings` 時，
  不會加入 hook。
- `--no-log` 不會在磁碟上留下程式印出的內容。用 `peek --screen`、`wait --stable` 或 `attach` 查看。

回應會帶有程式的 `pid` 和畫面大小。可以反覆呼叫 `pairmux --json peek agent` 查詢，
成本很低，只需和多工器來回一次，再讀取幾個小檔案。程式執行期間會回報 `running` 和 `pid`，
結束後則回報 `dead` 和 `exit`，例如 `{"code":0}`，或執行 `kill -HUP <pid>` 後的 `{"signal":"HUP"}`。
內建後端只要回報 `dead` 就一定會附上 `exit`，伺服器結束後紀錄也會留在終端機狀態目錄。
tmux 不會回報 `exit`（v1.11.0 之前也不接受 `--size`）。
若需要完整功能，請設定 `PAIRMUX_BACKEND=builtin`，並替主程式指定專用的 `--socket`。
詳細說明請看[程式終端機](cli-reference.md#program-terminals)（英文）。
