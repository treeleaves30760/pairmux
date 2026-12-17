---
title: 基本概念
description: "了解 pairmux 如何運作。tmux 或內建多工器維持窗格運作，終端機紀錄保存輸出，阻塞式呼叫則在指令完成、出現提示或逾時時回傳。"
---

# 基本概念

這一頁寫給正在評估設計的工程師。除了介紹 pairmux 的功能，也會說明*為什麼*這樣設計。

pairmux 刻意**不**另做一套終端機模擬器，也不會安裝背景服務來管理終端機狀態。
運作中的窗格由多工器管理。有裝 tmux 時就用 tmux，否則用小型的內建伺服器，
需要時才啟動，用完會自行結束。針對同一個執行中的窗格，pairmux 提供指令完成結果、
擷取輸出的終端機紀錄、方便模型閱讀的檢視方式，並限制每個終端機同時只能有一個 `run` 寫入者。
如何在兩種後端之間選擇，請看[終端機後端](#terminal-backends)。

:::info v1.0.0 新功能
新增內建後端與 Windows 原生支援。v0.6.0 和更早的版本一律使用 tmux。
:::

## 架構 {#architecture}

![概念圖：你在最上層，lead 操作多個 worker，worker 再操作自己的子 agent。回報逐層往上傳，各個前端讀取同一棵樹。](/img/concept-agent-tree.svg)

終端機裡的 agent 自己也能使用 pairmux，因此同一套架構能一層層往下延伸。
層級和操作範圍請看 [Agent 階層](./guides/agent-hierarchy.md)。要從外部追蹤整棵樹，請看[整合](./integrations.md)。

```mermaid
flowchart LR
  subgraph agents [Agents]
    A1[Agent A<br/>uses its own Bash tool]
    A2[Agent B<br/>read-only observer]
  end
  subgraph cli [pairmux processes]
    RUN[run]
    INPUT[send]
    READ[wait / peek / log / ls]
    LOCK[writer lock<br/>flock per terminal]
    DETECT[completion and status<br/>OSC133 / sentinel / idle refresh]
    SHAPE[output shaping<br/>strip ANSI / collapse CR / truncate]
  end
  subgraph tserver [backend: tmux server or built-in server]
    P1[(pane build)]
  end
  J[(journal<br/>raw.log + index.jsonl)]
  H((human<br/>attach / watch))

  A1 --> RUN --> LOCK --> P1
  A1 --> INPUT --> P1
  A1 --> READ
  A2 -->|lock-free observation| READ
  READ --> J
  P1 -->|raw output bytes| J
  J --> DETECT --> SHAPE --> A1
  SHAPE --> A2
  H <-->|attach| P1
  H -->|pairmux note| J
```

`run` 和 `wait` 這類終端機操作都是一般行程，會輪詢終端機紀錄，等到條件成立就結束。
`watch` 和 `mcp serve` 則會在儀表板開啟或 MCP client 維持連線期間留在前景。
pairmux 不安裝背景常駐程式。tmux 沿用平常的伺服器，內建伺服器則按需啟動、閒置時自行結束。
跨指令保留的狀態分別存在兩處：一是後端替各窗格保存的中繼資料（tmux 後端用窗格的使用者選項），
會隨窗格建立和消失。另一處是指定的狀態根目錄下，每個通訊端各自使用的紀錄命名空間。

## 終端機後端 {#terminal-backends}

每次 pairmux 指令只執行一小段時間，兩次指令之間仍得有人維持終端機運作。
pairmux 有兩種後端，共用同一套指令、envelope 和終端機紀錄。

**tmux**（tmux >= 3.2）本來就能繪製畫面、保留捲動紀錄，最重要的是讓人類能夠 `attach`。
pairmux 直接使用 tmux 的 `new-window`、`send-keys -l`、`pipe-pane`、`capture-pane`
和窗格選項等功能，紀錄的中繼資料則存放在一般檔案裡。`pairmux attach` 會用 tmux 用戶端
取代自己的行程，連到設定好的 pairmux 通訊端與工作階段。`peek --screen` 則透過
`capture-pane` 取得繪製好的畫面。人類和 agent 看到的是同一個真實窗格，
也能沿用熟悉的 tmux attach 和 detach 流程。

**builtin** 是 pairmux 為沒裝 tmux 的機器提供的小型伺服器，也是 Windows 上唯一的後端。
它在 macOS／Linux 透過 `/dev/ptmx`、在 Windows 透過 ConPTY 配置真正的 PTY。
伺服器就是同一個 `pairmux` 執行檔執行隱藏的子指令。第一個需要用到它的指令會啟動它，
使它脫離呼叫端的工作階段或主控台。每個端點（由 `--socket`／`PAIRMUX_SOCKET` 指定名稱）
各有一個伺服器。連續約 30 秒沒有終端機也沒有連線時，伺服器就會自行結束，
所以不必另外安裝、監督或停止服務。它會維護虛擬畫面，讓 `peek --screen` 和 tmux 的
`capture-pane -p` 有相同的行為。程式輸出從第一個位元組就開始記錄，終端機大小預設和 tmux
一樣是 220x50。`attach` 會讓人類的終端機直接連到窗格（請看[與人類協作](./guides/human-collaboration.md#the-three-human-commands)）。

不論哪種後端，attach 都不會讓某一方獨占終端機。人類交還控制權時，會用 `note` 明確告知。
`E_TMUX` 沿用了早期的名稱，現在表示後端（tmux 或內建伺服器）出了問題。
內建後端的錯誤會附上專用的處理提示。

兩種後端的新終端機都會沿用建立它的 `pairmux` 指令所用的環境（`PATH`、虛擬環境、
匯出的變數和憑證），再加上 pairmux 自己的 `PAIRMUX_*` 變數。原本 tmux 會把當初啟動伺服器的
行程環境交給所有窗格，這裡只從 tmux 取得描述窗格本身的變數（`TMUX`、`TMUX_PANE`、
`TERM`、`COLORTERM`、`TERM_PROGRAM`、`TERM_PROGRAM_VERSION`、`PWD`）。
在 tmux 上，環境透過終端機狀態目錄裡只有擁有者能存取的暫存檔傳遞，不會放到指令列上，
因此 `ps` 不會列出這些機密資訊。窗格最先執行的是隱藏的輔助程式 `pairmux __pane-exec`。
它讀取並刪除這個檔案後，就用指定的程式取代自己，因此該程式仍是窗格本身的行程。
若想調整終端機裡看得到的環境，請改變執行 `pairmux new` 時的環境。

### 選擇後端 {#choosing-a-backend}

`PAIRMUX_BACKEND` 可設為 `tmux`、`builtin` 或 `auto`（等同未設定）。
自動選擇以端點為單位，所以即使有很多短暫執行的 pairmux 行程先後操作同一批終端機，
選用的後端也會一致。

1. 在 Windows 上 → `builtin`。Windows 上設定 `PAIRMUX_BACKEND=tmux` 會出錯。
2. 這個通訊端已有內建伺服器在執行 → `builtin`。安裝 tmux 之前建立的終端機，裝好後仍能連線。
   但如果同名通訊端也有 tmux 伺服器在跑，就會用 `tmux`，繼續顯示它管理的終端機。
3. PATH 裡有 tmux 3.2 以上版本 → `tmux`。原有使用者的操作方式不變，正在執行的 tmux
   終端機也留在原處。若 tmux 太舊，就會略過它，改用 `builtin`。
4. 其餘情況 → `builtin`。

每個終端機建立時都會把 `PAIRMUX_BACKEND` 設成自己使用的後端，因此在裡面開下一層 pairmux
也會用同一個後端。設定值無效時，終端機指令會回傳 `E_BAD_ARGS`，
`help`、`version`、`doctor`、`skill` 和 `update` 仍可使用。
`pairmux doctor` 會在第一行列出選用的後端和原因。

### 內建後端的執行階段目錄 {#the-built-in-runtime-directory}

內建伺服器會把通訊端（`<socket>.sock`）、確保只有一個執行個體的鎖（`<socket>.lock`）
和診斷紀錄（`<socket>.log`）放在各使用者專屬的執行階段目錄。
同一目錄下還有啟動鎖（`<socket>.start`），指令啟動或終止伺服器時會持有這把鎖，
多個指令同時啟動也只會開一個伺服器。

| 平台 | 目錄 |
| --- | --- |
| macOS／Linux | 依序取 `$PAIRMUX_TMPDIR`、`$TMUX_TMPDIR`、`/tmp` 中第一個有值的位置，再接上 `pairmux-<uid>/` |
| Windows | 優先用 `%PAIRMUX_TMPDIR%`，否則用 `%LOCALAPPDATA%\pairmux`，再接上 `run\` |

在 Unix 上，目錄建立時權限為 0700。若擁有者是其他 uid，或群組及其他人有權存取，
pairmux 會拒絕使用，因為能連上通訊端的人就能在你的終端機裡輸入內容。
和 tmux 一樣，用戶端每次連線前都會檢查目錄，以免把環境變數和按鍵送到別人準備好的通訊端。
在 Windows 上，建立目錄時會設定只允許你和 SYSTEM 存取的 ACL（即使 `PAIRMUX_TMPDIR`
在共用磁碟機上也能保持私密）。若目錄屬於其他帳號，pairmux 會拒絕使用。
在 Unix 上，通訊端從建立起就只限本人存取，伺服器要求的權限是 0600。正常結束時，
伺服器通常會移除通訊端、鎖和目前的紀錄檔。若伺服器當機，下次啟動時會把舊紀錄檔的
最後 1 MiB 存成 `.log.1`。若封存失敗，伺服器會提出警告並繼續啟動。此時若紀錄檔超過
4 MiB，就只保留最後 2 MiB。`pairmux doctor` 會列出這兩個檔案中實際存在的路徑。

通訊端路徑上限約 100 位元組。
名稱太長時會改用雜湊摘要命名。如果目錄本身就太深，操作會失敗，並提示把 `PAIRMUX_TMPDIR`
設成路徑較短、可寫入的目錄。Windows 伺服器執行的是此目錄下的私有副本
`pairmux-muxd-<hash>.exe`，因此即使終端機還開著，升級時也能替換已安裝的 `pairmux.exe`。

## 一切以終端機紀錄為準 {#the-journal-single-source-of-truth}

建立終端機時，窗格輸出的**原始位元組**會持續寫入紀錄。在 tmux 上透過 `tmux pipe-pane`
寫入，內建後端則由伺服器自己從程式輸出的第一個位元組開始記錄。
繪製後的畫面（`capture-pane` 或內建虛擬畫面）只用來輔助查看「現在畫面長什麼樣子」。

```text
<state-root>/              # 先用 PAIRMUX_STATE_DIR，否則用 $XDG_STATE_HOME/pairmux，
                           # 再不然用 ~/.local/state/pairmux
  .sockets/<sha256(endpoint identity)>/
    <terminal>/
      raw.log       # 原始輸出位元組（權限 0600）
      index.jsonl   # {ts, type, cmd_id, offset, exit_code?, text?}，每行一個事件
                    # type: created | cmd_start | cmd_end | note | sent
                    #       approval | authorization | turn_start | turn_end | turn_blocked
      meta.json     # 名稱、窗格 ID、shell、模式、通訊端
```

`approval` 記錄核准請求。pairmux 會先用 `authorization` 記下決定（`approved`、`denied` 或
`withdrawn`），再清除請求。這個事件不會喚醒 `wait`，也不能證明輸入已送達。清除請求後，
後續的 `note` 才會喚醒 agent。若決定是核准，會等輸入送達才寫入這則留言。
若寫入終端機失敗，則可能改成留下警告。

有了這份紀錄，就能輕鬆處理三個原本棘手的問題。

- **截短輸出一定會告知。** 整理後的指令回應包含 `head` 和 `tail`，另附 `truncated.get_full`
  指令。只讀取最近一段內容時，也會用 `omitted_bytes` 回報開頭略過的原始位元組數，
  並提示執行 `pairmux log <name> --range 1:end`。
- **捲出畫面的內容仍在。** 明確指定 `pairmux log --grep`／`--range`／`--cmd` 時，
  會查詢所選範圍的完整紀錄，不受目前可見畫面或最近一段位元組的限制。
- **多個 agent 讀取不用上鎖。** 讀檔不需要協調，任意數量的 agent 都能觀察同一個終端機，
  例如一起追蹤同一台開發伺服器的紀錄。

`run` 會記下送出指令時的紀錄位元組位移量（`cmd_start`），以及完成標記的位置（`cmd_end`），
再整理兩者之間的位元組，取得該指令的輸出。

`sent` 記下 `send` 已送達輸入，只記形式（`text+enter`）而不記內容。
這是因為人類接手時可能用 `send` 輸入憑證，而這份檔案的保存時間比畫面長。
有了這個事件，即使終端機裡沒有指令完成，也能把留言標記為已回應。請看[與人類協作](./guides/human-collaboration.md)。

## 用阻塞式 CLI 提醒呼叫端 {#the-blocking-cli-as-the-poke}

tmux 端點的識別資訊包含正規化後的 `TMUX_TMPDIR`、uid 和 tmux 通訊端標籤。
內建後端會對另一組識別資訊計算雜湊，取得獨立的命名空間，因此兩個後端各有一個
`build` 終端機也不會衝突。使用雜湊能限制路徑長度，並防止不同伺服器上的同名終端機
共用中繼資料。每個後端只列出自己管理的終端機，包含執行中和已結束的終端機。
舊版 tmux 使用一般預設端點留下的紀錄，仍能從 `<root>/<terminal>/` 讀取，不會自動搬移。
這項相容機制只適用於 tmux。舊版自訂通訊端的中繼資料缺少足夠資訊，無法安全判斷屬於哪個
完整端點，因此不會歸入任何端點。

要解決「*agent 該在什麼時候讀取輸出？*」這個問題，不需要推播管道。
agent 呼叫 shell 工具時**本來就會等它回傳**，因此 pairmux 讓 CLI 負責等：

> `pairmux run` 會持續輪詢，直到看到完成標記、畫面停在可辨識的提示或逾時。
> `pairmux wait` 會輪詢指定的閒置、字串比對或人類留言條件，同時更新窗格是否仍在運作的資訊。
> 窗格結束或等待逾時也會回傳。

agent 不必在外面用 `sleep` 反覆查看輸出。輪詢和偵測輸出是否靜止都在 CLI 裡處理，
呼叫端明確決定要等多久。`run` 逾時不算失敗，會回傳 `status: running`、
目前最後幾行輸出和 `next` 步驟。`wait` 逾時會回傳 `status: timeout`，
並建議再等一段有上限的時間。等待特定字串時只會掃描開始等待後新增的位元組。
先前的輸出請用 `log --grep` 查詢。需要完全不漏接時，務必在事件發生前就開始等。

## 完成偵測與閒置判斷 {#completion-detection-and-the-idle-backstop}

所有操作的關鍵是知道指令*何時完成*，以及結束碼是多少。終端機會儲存兩種完成偵測模式之一。
等待閒置是另一道確認狀態的機制。

1. **OSC 133 shell 整合（優先使用）。** `new` 用 `--rcfile` 啟動 bash，透過 `ZDOTDIR`
   載入銜接用的啟動檔來啟動 zsh。Fish 4+ 原生就會送出相容標記，因此 pairmux 直接啟動選定的
   fish 執行檔，保留使用者的設定。PowerShell 會在指令內包裝提示函式（請看 [Windows](#windows)）。
   掃描紀錄時，pairmux 接受以 BEL 或 ST 結尾的 OSC 133 `A`／`B`／`C`／`D` 標記，
   也認得 fish 的屬性。`D` 帶有結束碼。使用此機制的終端機會回報 `mode: hooks`。
2. **哨兵標記（互動式 shell 的備用方式）。** 無法辨識的互動式 shell 和 `cmd.exe`
   會為 `run` 送出的指令加上不顯示在畫面上的 OSC 標記。原本支援 hook 的 shell 若沒送出
   就緒標記，也會改用此模式。類 POSIX shell 透過 `$?` 填入上一個指令的狀態，
   fish 用 `$status`，`cmd.exe` 用 `ERRORLEVEL`。這些終端機會回報 `mode: sentinel`。
3. **等輸出靜止再更新狀態（最後確認）。** `wait --idle` 會先觀察輸出是否靜止，再更新窗格是否
   存活和指令是否完成的狀態。沒有輸出不代表完成。指令仍在執行就繼續等，遇到提示回傳
   `awaiting-input`，只有 shell 確實閒置才回傳 `idle`。

為了符合 envelope 結構只有兩種模式的規定，`new --cmd` 建立的程式終端機也會儲存
`mode: sentinel`，但不接受 `run`，pairmux 也不會替裡面的每個指令附加完成標記。
請用 `send`／`wait`／`peek` 操作。窗格存在時基本狀態是 `running`，結束後是 `dead`。
若觀察到畫面停在可辨識的提示，狀態會進一步判定為 `awaiting-input`。

`pairmux doctor` 會回報各種 shell 實際達到的偵測層級，包括 `hooks-no-C`。
bash 3.2 和 pairmux 的 PowerShell 提示包裝函式會送出 `A`／`D`，卻不會送出 `C`（輸出開始）
標記，所以能偵測指令完成，但人類在中途插入操作時，比較難準確對應是哪個指令。
`hooks-no-C` 只用於診斷，終端機儲存和回報的模式仍是 `hooks`。
有完整 hook 時，完成訊號會與 *pairmux 自己*的指令標記配對，因此人類在同一個窗格輸入指令，
不會讓 pairmux 誤以為自己的指令已經完成。

## 限制讀取量與明確指定讀取範圍 {#bounded-and-explicit-reads}

目前的原始紀錄會保留下來，平常查看時則刻意限制讀取量。`peek` 先讀最後 64 KiB，
再套用行數上限。`log` 預設讀最後 4 MiB，回傳整理後的最後 500 行。
若受到位元組上限截斷，`truncated.omitted_bytes` 會列出開頭確切省略了幾個位元組，
`omitted_lines` 則描述在實際讀到的資料中整理輸出時省略的行數。
可以直接執行回應裡的 `pairmux log <name> --range 1:end` 取得完整內容。

明確指定 `log --cmd N`、`--grep RE` 或 `--range A:B`／`A:end`，就會讀取所選範圍的完整紀錄。
這是呼叫端主動選擇的範圍，因此回應可能很大。

### 偵測 awaiting-input {#awaiting-input-detection}

pairmux 也會留意指令是否**停止輸出，而且最後一行像是提示**，例如 `[y/N]`、`password:`、
分頁器的 `--More--`／`(END)`，或「press any key」。這時會把 `running` 進一步判定為
`awaiting-input`。pairmux 只會回報狀態，絕不自動回答。

詢問密碼、通關密語、通行碼、PIN、OTP／MFA／驗證碼、API 金鑰、權杖的提示，
以及常見語系（zh、de、fr、ja、es、pt、ko、ru）的標準 sudo 密碼提示，都會被歸類為
**機密資訊**。回應會顯示 `do NOT guess or type secrets`，不會建議送出答案，
而會引導 agent 交給人類（`wait --human --notify`，收到留言或提示已獲回答時結束等待）。

判斷是否涉及機密資訊的依據之一是窗格的終端機行規程。核心仍在組合一整行輸入，卻已關閉回顯，
這就是 `getpass()` 的做法。不論工具、語言，甚至完全沒有符合的文字規則，都能藉此辨認憑證提示。
Windows 沒有 tty，但虛擬主控台的輸入模式也提供這兩項資訊（整行輸入對應 `ICANON`，
輸入回顯對應 `ECHO`）。pairmux 透過短暫執行的輔助程式讀取，限制請看 [Windows](#windows)。
另一項依據是提示用詞。即使終端機只是停在一行中間達十秒，也會回報有未辨識的提示，
讓罕見的問題也有機會被注意到。靠*用詞*辨認仍可能漏掉提示。漏掉時終端機會維持
`running`（絕不自動回答）。可以用 `PAIRMUX_SECRET_PROMPT_RE` 補上適合你環境的比對規則。
請看[與人類協作](./guides/human-collaboration.md)。

## 從回應得知下一步 {#self-teaching-output}

不能假設 agent 會記得文件的每個細節，因此需要採取行動的回應都內附依序排列的 `next` 清單。
項目可能是安全須知、需要替換的預留位置或指令。請按順序遵循指示、代入實際值，
再執行第一個適用的指令。輸出被截短時會附上 `get_full`，等待輸入時會附上 `send` 範例
（或機密資訊的交接規則），終端機忙碌時則會指出誰持有鎖。skill 教 agent 整體流程，
每次回應則告訴它下一步怎麼做。

## 並行操作與鎖定 {#concurrency-and-locking}

- **讀取**（`peek`、`log`、`ls`、`wait`）不需上鎖，也不會記錄讀取動作。
- **寫入指令**（`run`）會取得該終端機的 `flock`。若有人持有鎖，pairmux 不會排隊，
  會立即回傳 `E_BUSY` envelope，列出持有者的 pid。
- **互動式輸入**（`send`）刻意略過這把鎖，讓你在對應的 `run` 呼叫還在等時就能回答程式。
  這個機制不會強制指定由誰操作。每個答案只送一次，再用 `wait`／`peek` 觀察。
- **建立終端機**時會另外依名稱保留位置，所以同時呼叫多次 `new --name X` 也只會建立一個窗格。
- **人類**透過 `attach`（原生 tmux 用戶端或內建後端的直接連線）輸入時會略過鎖。
  有人連線時，`send` 會提醒 agent。`note` 會寫入紀錄，單純 attach 不會產生事件，
  所以人類交還控制權時要留言。

## Windows {#windows}

在 Windows（10 1809 以上版本，x86-64 或 ARM64）上，pairmux 一律透過 ConPTY
使用內建後端，不需要 tmux 或 WSL。這是新加入的支援。CI 在代管的 Windows Server 2025
執行器上驗證過，也在實體 Windows 11 x86-64 電腦上通過驗收（透過 ConPTY 操作
Windows PowerShell 5.1、cmd.exe 和 Git Bash 終端機，包含由人類 `attach`）。
ARM64 版還沒在實機驗收，CI 會在原生 Windows ARM64 執行器（`windows-11-arm`）上跑單元和封裝測試。
你仍可使用 WSL。pairmux 在 WSL 裡是 Linux 程式，選擇後端的方式和 Linux 相同。

- **Shell。** 新終端機會依序嘗試啟動 PowerShell 7（`pwsh.exe`）、Windows PowerShell
  （`powershell.exe`）和 `%COMSPEC%`（通常是 `cmd.exe`）。只有 `$SHELL` 指向現有檔案時
  才會採用，因為 Git Bash 匯出的 `/usr/bin/bash` 在 Windows 上無法啟動。
  所有平台都能用 `PAIRMUX_SHELL` 覆寫 shell 選擇，例如 `PAIRMUX_SHELL=C:\Program Files\Git\bin\bash.exe`。
- **完成偵測。** PowerShell 終端機使用 `hooks` 模式。載入使用者設定檔後，指令內的提示包裝函式
  會送出帶有結束狀態（`$?`／`$LASTEXITCODE`）的 OSC 133 `A`／`D` 標記。
  函式透過 `-NoExit -EncodedCommand` 傳入，所以不受指令碼執行原則限制。因為不送出
  `C` 標記，`doctor` 會回報 `hooks-no-C`。`cmd.exe` 使用 `sentinel` 模式
  （`cmd /v:on /k`，從 `ERRORLEVEL` 取得結束狀態）。Git Bash 使用和 Unix 相同的 bash hook 啟動檔。
- **程式終端機。** `new --cmd` 會透過 shell 執行指令，分別使用 PowerShell 的
  `-EncodedCommand`、`cmd /s /c` 或 `bash -lc`。
- **提示偵測。** 由於沒有 tty，pairmux 會用短暫執行的隱藏輔助程式（`pairmux __console-probe`，
  結果快取約一秒）讀取虛擬主控台的輸入模式。`ENABLE_LINE_INPUT` 對應 `ICANON`，
  `ENABLE_ECHO_INPUT` 對應 `ECHO`。只要採整行輸入且關閉回顯，不論用詞都會被歸為機密提示。
  許多 Windows 工具會逐鍵讀取（Win32-OpenSSH、Go 的 `x/term`、Python 的 `getpass`、
  PowerShell 的 `Read-Host -AsSecureString`）。輸入模式無法判斷這些情況，只能依據提示用詞，
  可用 `PAIRMUX_SECRET_PROMPT_RE` 擴充。終端機是在等待還是工作中，則由主控台上各行程的
  執行緒狀態判斷。因此需要推斷的情況（尚未換行就停止輸出，或自行讀取按鍵的程式處於閒置狀態）
  處理方式和 Unix 相同。終端機的 `meta.json` 會為此將 `tty` 記為 `conpty:<pid>:<creation time>`。
  升級之前建立的終端機仍只靠用詞偵測。設成 `PAIRMUX_CONSOLE_PROBE=0` 會停用輔助程式，
  只保留用詞判斷。
- **終端機介面。** Windows Terminal 和支援 VT 輸入的 Windows 10 1809+ conhost 都能使用
  `pairmux tui`（別名 `ui`），直接在主控台輸入 `pairmux ls` 也會開啟介面。
  如果主控台不支援 VT 輸入，`ls` 會顯示表格，`tui` 則會回傳 `E_BAD_ARGS`。
  Windows 不把 Git Bash（mintty）視窗當成主控台，因此 `ls` 在裡面也會印出表格。
  開啟「快速編輯」（Quick Edit）時，按滑鼠會選取文字，TUI 收不到點擊，但鍵盤仍可用。
- **行程生命週期。** `kill` 會透過工作物件（job object）結束該終端機的整棵行程樹。
- **通知與更新。** `--notify` 會嘗試透過 Windows PowerShell 顯示通知。用 uv 安裝到固定環境的工具
  可以用 `pairmux update` 更新。它會確認 `pairmux.exe` 副本和工具環境裡的執行檔相同，
  在 uv 替換前將執行中的檔案改名為 `pairmux.exe.old-<pid>`，若 uv 失敗再改回原名。
  安裝時自訂了 `UV_TOOL_DIR`，卻從執行檔目錄的副本呼叫更新，或路徑含有 ` (`，都會被拒絕。
  詳見 [CLI 參考](cli-reference.md#update-v060)（英文）。

## 狀態與模式 {#statuses-and-modes}

完整的狀態和模式對照表請看 [CLI 參考](cli-reference.md#statuses)（英文）。簡單來說，終端機有 `idle`、`running`、
`awaiting-input`、`dead` 四種狀態，暫時無法可靠判斷即時狀態時會顯示 `unknown`。
每個終端機會儲存 `hooks` 或 `sentinel` 其中一種模式。對 `--cmd` 建立的程式終端機而言，
`sentinel` 只是結構中的標籤，無法據此推斷 pairmux 會替每個指令插入標記。
