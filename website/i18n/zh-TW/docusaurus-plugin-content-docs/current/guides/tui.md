---
title: TUI 操作介面
description: "用 pairmux tui 在同一個畫面監看和操作整棵 AI agent 樹。認識各區塊、狀態符號、按鍵、滑鼠操作與活動檢視，並接手回答提示。"
---

# TUI 操作介面

`pairmux tui` 讓你在同一個主控台監看和操作底下所有終端機，包括你啟動的 agent、
它們啟動的 worker，以及這些 worker 的子 agent。在你自己的互動式終端機直接執行
`pairmux ls`（或 `list`）也會開啟 TUI。agent、管線、加了 `--json` 的呼叫，
以及在 pairmux 終端機裡執行的指令，都仍會拿到純文字清單，所以 agent 不會卡在 TUI 裡。

![pairmux TUI：左邊是即時顯示狀態的 agent 樹，右邊是所選 agent 的畫面。](/img/tui-overview.svg)

## 看懂畫面 {#reading-the-screen}

版面沿用 [btop](https://github.com/aristocratos/btop) 的設計。每個區域都是一個方框，名稱和操作項目都放在邊框上。
每項操作的快捷鍵都會醒目顯示，看著畫面就能查按鍵。邊框上的每個標籤也都是按鈕。

| 區域 | 顯示內容 |
|---|---|
| **頂端列** | 端點和後端（`pmxdemo · tmux`）、各狀態的數量，以及時鐘 |
| **terminals** 方框 | 整棵樹。每列依序顯示收合箭頭、狀態符號、名稱、狀態簡稱（`run`、`input`、`idle`、`dead`）和距離上次輸出的時間，剩下的空間顯示執行中指令的開頭。`✉N` 表示 agent 還沒讀的留言數，`+N` 表示收合的子樹裡有幾個終端機 |
| **preview** 方框 | 所選終端機。第一行顯示執行中的完整指令（放不下時以 `…` 截短），接著是建立的時間和方式，下方是 **¹screen**（目前畫面）或 **²activity**（過去的指令、結束碼和留言） |
| **底部列** | 所選終端機的操作提示，或你上次操作的結果，以及全域按鈕 |

狀態符號分別是 `●` 執行中、`◆` 需要輸入、`○` 閒置、`✕` 已結束。
選到需要輸入的終端機時，底部列會轉成黃色，告訴你怎麼回答。

終端機寬度達 110 欄時，兩個方框會並排。清單較窄，約占 38%（42 到 84 欄），
其餘空間留給預覽。更窄的終端機會改成上下排列。名稱超出欄寬時，結尾會顯示 `…`。
選取該列後，稍等一下，名稱就會捲動，讓你讀完整個名稱。

### 讓全螢幕程式配合預覽大小 {#full-screen-programs-fit-the-preview}

Claude Code、Codex、vim、htop 等全螢幕程式會依照終端機大小繪製畫面。為了讓 agent 的輸出
不換行，終端機大小是 220x50。如果直接裁切，預覽框只看得到左上角。因此當你選到這類程式，
TUI 會把該終端機調成預覽框的大小，讓程式重新繪製。attach 時一樣會用滿你的整個終端機，
回到 TUI 後又會配合預覽大小。選到別列或離開 TUI 就會恢復原來的大小。

只有執行全螢幕程式的終端機才會調整大小，包含以下幾種。

- 任何使用替代畫面的終端機（vim、less、htop 和大多數 TUI）。
- 程式終端機（`pairmux new --cmd claude`）裡的程式直接讀取原始按鍵、隱藏游標或要求接收滑鼠事件。Claude Code 和 Codex 就是用這種方式直接在目前畫面繪製介面。
- shell 終端機裡執行中的指令直接讀取原始按鍵，同時隱藏游標或要求接收滑鼠事件，例如在 shell 輸入 `claude`。

停在提示或正在建置的 shell 不會改變大小，移動選取列不會中斷 agent 的指令，
也不會往任何終端機輸入內容。有人 attach 的終端機會維持對方的尺寸。
選取列停留片刻後才會調整大小。預覽小於 40x10 或正在顯示活動檢視時也不會調整。
如果 TUI 突然被終止，來不及還原，內建後端會在約 20 秒後還原大小。
tmux 後端則等下次執行 `pairmux tui` 或 `pairmux attach` 時還原。

### 當終端機把符號顯示成兩格寬 {#terminals-that-draw-symbols-double-width}

許多符號（`●` `◆` `─` `│` `╭` `…`）在東亞文字寬度分類中屬於寬度不定（*Ambiguous*）的字元。
中日韓文環境常把它們顯示成兩格寬，方框就會錯位，滑鼠點選的位置也跟著偏移。
因此 TUI 啟動時會查詢游標位置，確認終端機把每個符號畫成幾格寬，最多等約 200 ms。
測出寬度為兩格的符號就改用 ASCII。方框用 `+` `-` `|`，邊框按鈕用 `[label]`，
`*` 代表執行中、`!` 代表需要輸入、`o` 代表閒置、`x` 代表已結束、`>` 代表目前選取列，
`v`／`>` 則是收合箭頭。其他文字，例如中日韓文名稱或輸出，也會依實際寬度計算，維持對齊。

終端機若沒回應查詢，TUI 會沿用原本的符號。如果你的終端機把符號畫成兩格寬卻沒有回應，
可以自行設定 `PAIRMUX_TUI_AMBIGUOUS_WIDTH`，讓 TUI 略過查詢。

- `PAIRMUX_TUI_AMBIGUOUS_WIDTH=1` 使用原本的符號。
- `PAIRMUX_TUI_AMBIGUOUS_WIDTH=2` 使用 ASCII 符號。

其他值會被忽略，TUI 仍會查詢終端機。

## 按鍵和按鈕 {#keys-and-buttons}

| 按鍵 | 按鈕或滑鼠操作 | 功能 |
|---|---|---|
| `↑` `↓`／`j` `k`、`PgUp` `PgDn`、`g` `G` | 在清單上捲動滾輪 | 移動選取列 |
| `⏎`／`a` | `⏎ attach`，或再按一下已選取的列 | attach，按 `Ctrl-b d` 離開後回到 TUI |
| `n` | `new` | 在最上層建立終端機（名稱、指令，例如 `claude` 或 `codex`、目錄、層級） |
| `c` | `child` | 在所選終端機底下建立新終端機，作為它的子 agent |
| `d` | `delete` | 終止仍在執行的終端機（包含底下所有層級，保留紀錄），或刪除已結束終端機的紀錄 |
| `x` | `x prune dead` | 刪除整棵樹中所有已結束終端機的紀錄 |
| `space` `←` `→` | `␣ fold`，或按一下 `▾`／`▸` | 收合或展開下層終端機 |
| `/` | `/ filter` | 依路徑、指令或狀態篩選，按 `esc` 清除 |
| `1` `2`／`tab` | `¹screen` `²activity` | 切換預覽內容 |
| `o` | `open` | 全螢幕開啟預覽並可捲動。畫面檢視會顯示所有保留的輸出紀錄 |
| `i` | `input` | 送出一行輸入（絕對不要輸入機密資訊，需要時請 attach） |
| `m` | `m note` | 留下訊息，該終端機的 agent 會在下次回應中看到 |
| `:` | `: command` | 執行任一 pairmux 指令，直接在這裡讀取輸出 |
| `r`、`?`、`q` | `refresh`、`? help`、`quit` | 立即重新整理、顯示按鍵清單、離開 |

按一下按鈕和按對應的按鍵效果相同。破壞性操作會先開啟對話框詢問，`yes` 和 `no` 也都是按鈕。

在 tmux 裡 attach 會開啟巢狀 tmux 用戶端，請按 `Ctrl-b Ctrl-b d` 離開。
attach 期間 TUI 會暫時關閉自身的滑鼠事件回報，讓窗格收到滑鼠操作，回到 TUI 後再開啟。

## 接手回答 agent 交給你的提示 {#answering-a-prompt-an-agent-handed-you}

遇到密碼或通關密語提示時，agent 不得自行輸入，必須用
`pairmux wait <name> --human --notify` 交接。終端機會顯示為 **needs input**。

![TUI 選取了 deploy：它需要輸入，預覽顯示 sudo 密碼提示，底部列提醒你 attach 並回答。](/img/tui-handoff.svg)

按 `⏎`（或按兩下該列），直接在實際程式裡輸入答案，再按 `Ctrl-b d` 離開。
提示一經回答，agent 就會結束等待，過程中看不到你輸入的密碼。回到 TUI 後按 `m` 留言，
告訴 agent 你做了什麼。agent 這一端的操作方式請看[與人類協作](./human-collaboration.md)。

## 查看終端機的活動紀錄 {#what-a-terminal-has-been-doing}

按 `2`（或 `tab`）把預覽切到 **activity**。這裡會先顯示終端機的資訊、它所管理的對象和
紀錄存放位置，接著列出每個指令的結束碼和執行時間、每則留言和 agent 是否已讀，
以及送到終端機的每個輸入事件。按 `o` 可以全螢幕開啟。

![lead 的活動檢視：先顯示路徑、狀態與層級，再列出各指令的結束碼和執行時間，以及 agent 還沒讀的一則留言。](/img/tui-activity.svg)

## 直接在 TUI 執行 pairmux 指令 {#running-pairmux-commands-in-place}

按 `:` 可以執行任一 pairmux 指令。方便閱讀的文字輸出會顯示在可捲動的閱讀視窗裡，
下次重繪畫面也不會像捲動緩衝區的內容一樣被清掉。`{}` 代表選取的路徑（`log {} --cmd 3`、
`peek {}`），按 `↑` 可以叫回上一個指令。費時的 `run` 或 `wait` 會在背景執行，樹狀清單會持續更新。
`ls`、`peek`、`log` 和 `doctor` 等唯讀指令可按 `r` 重新執行。

![閱讀視窗顯示在 TUI 裡執行 pairmux ls --tree 的結果，邊框上有翻頁和重新執行的按鈕。](/img/tui-command.svg)

TUI 會拒絕接管終端機或持續執行不會結束的指令（`attach`、`watch`、`tui`、
`events`、`mcp serve` 和 `update`），並告訴你可以怎麼做。

## 限制 {#limits}

- TUI 需要互動式終端機。在 Windows 上，請用 Windows Terminal 或支援 VT 輸入的 Windows 10
  1809+ 主控台（conhost）。舊主控台執行 `pairmux tui` 會收到 `E_BAD_ARGS`，直接執行
  `pairmux ls` 則會印出表格。這時請用 `pairmux watch` 和 `pairmux attach`。
  Windows 不把 Git Bash（mintty）視窗當成主控台，所以 `ls` 也會印出表格。
- Windows 主控台若開啟「快速編輯」（Quick Edit），按滑鼠會選取文字，TUI 收不到點擊。
  鍵盤仍然可用。要使用滑鼠，請到主控台的內容設定關閉「快速編輯」。
- `NO_COLOR` 會關閉色彩，保留版面和按鈕。
- TUI 定時讀取和 CLI 相同的狀態（`--interval`，預設 1 秒）。如果程式也需要同樣的即時資訊，
  請訂閱 [`pairmux events`](../integrations.md)，不要從 TUI 畫面擷取。
