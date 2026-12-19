---
title: 核准政策
description: "透過 pairmux 的交接與留言機制，暫緩 agent 要執行的破壞性指令，例如強制推送或 terraform destroy，等人類核准或拒絕。"
---

# 核准政策

*適用於 v1.8.0+。* v1.7.0 和更早的版本沒有政策檔，無法辨識 `approve`、`deny` 和
`policy` 指令，`run` 和 `send` 也不會回傳 `pending-approval`。

一般交接是程式先開口詢問，例如要求輸入密碼或顯示 `[y/N]`。但許多危險指令根本不會問，
像是 `git push --force`、`rm -rf ~/projects`、`terraform destroy`、`kubectl delete`、`DROP TABLE`。
核准政策會檢查 `run` 的指令、`send --text` 的文字、`send --hex` 中每行可列印的文字，
以及 `tell` 和 `ask` 加入開場說明前的訊息。符合 `ask` 規則時，pairmux 會暫緩輸入，等人核准或拒絕。
agent 用 `wait --human` 等待，這時還沒鍵入任何內容。對於 `new --cmd` 或 `new --` 後的引數清單，
pairmux 會在建立終端機時檢查程式指令列。此時還沒有終端機可以保留請求，所以符合 `ask` 或
`deny` 規則都會拒絕啟動。

建立檔案後才會啟用政策。沒有檔案時，pairmux 的行為和以前完全一樣。

## 政策會檢查哪些輸入 {#what-the-policy-can-see}

這項防護措施能幫助願意配合的 agent 避免失誤，**不提供沙箱隔離**。pairmux 每次只檢查一次呼叫的內容。
agent 可以把一條指令拆成多次呼叫，例如分別送出 `rm ` 和 `-rf`。這兩次呼叫都沒有完整的 `rm -rf`。
agent 也以你的使用者身分執行，所以它可以做以下幾件事。

- 略過 pairmux，直接用自己的 shell 工具執行指令。
- 修改或刪除政策檔，或把 `PAIRMUX_POLICY` 指向另一份檔案。
- 清除 `approve` 會檢查的環境變數。
- 把指令寫進腳本，或換一種寫法避開所有規則。

下列輸入不在規則的比對範圍內。

- 人類 attach 到窗格後親自鍵入的任何內容。
- 腳本內部執行的指令。執行 `./deploy.sh` 時，只會比對 `./deploy.sh` 這串文字。
- 具名按鍵和單獨使用的 `--enter`。[有請求待核准時](#details)仍會擋下送出操作。
- 程式終端機（`new --cmd`）啟動後所做的任何事。建立時會比對它自己的指令列（詳見下文）。

### 十六進位輸入 {#hex-input}

pairmux 先串接同一次 `send --hex` 呼叫的所有位元組，再比對可列印的 UTF-8 文字和定位字元。
CR 和 LF 都算送出一行，最後一行即使尚未送出也會檢查。下列三種解讀只要有一種符合規則就算符合。

1. 略過控制字元，不解析跳脫序列。單獨的 ESC 後面若有字母，會保留該字母。
2. 先移除完整的 CSI、OSC 和 SS3 序列，包括方向鍵和括號貼上模式的起訖標記。
   pairmux 能辨識 ESC 和 C1 兩種形式，也能辨識以 UTF-8 編碼的 C1 控制字元。
   儲存及還原游標位置的兩位元組序列（ESC 7 和 ESC 8）也會移除。
3. 在第二種解讀的基礎上，遇到 Ctrl-U 或 Ctrl-C 就另起一行。Backspace 和 DEL 會刪除
   同一行的前一個字元。Ctrl-W 會刪除行尾的空白字元和前一個單字。

這項防護措施不會模擬指令列編輯器，也不會檢查窗格裡已有的輸入。它無法還原用方向鍵、
Ctrl-A、Ctrl-K 或 Alt-Backspace 做的編輯。

例如，政策有 `ask ^rm -rf$` 這條規則時，`pairmux send work --hex 726d20 2d7266 0d`
會暫緩整次呼叫。每種解讀裡，除了空行以外，每行都以第一條符合的規則為準。任一行符合 `deny`
就會拒絕整次呼叫。沒有 `deny` 時，任一行符合 `ask` 就會暫緩整次呼叫。`allow` 只放行符合的那一行。
核准後會將原始位元組送出一次，保留原本的換行方式。待核准的請求會把這些位元組存進終端機的
狀態目錄，畫面上顯示的輸入內容也可能寫進終端機紀錄。別讓 agent 的輸入包含機密資料。

## 啟用政策 {#turn-it-on}

```bash
pairmux policy init          # 將起始規則寫入 ~/.config/pairmux/policy（詳見下文）
pairmux policy               # 顯示檔案和其中的規則
pairmux policy check "git push --force origin main"
```

```text
ask
command: git push --force origin main
rule:    ask \bgit\b.*\bpush\b.*(\s--force(-with-lease)?\b|...)   (/home/me/.config/pairmux/policy:13)
reason:  force push rewrites remote history
next:
  run would hold it until a human runs pairmux approve
```

`policy check` 不會執行指令。正式採用規則前，請先用它測試。

### 檔案位置 {#where-the-file-lives}

| | |
|---|---|
| 已設定 `PAIRMUX_POLICY` | 使用指定的檔案。檔案必須存在，缺少檔案就會報錯，不會當成沒有政策。 |
| 未設定 | 使用 pairmux 設定目錄下的 `policy`。若 `$XDG_CONFIG_HOME/pairmux/` 是絕對路徑就用它，否則 Windows 用 `%AppData%\pairmux\`，其餘用 `~/.config/pairmux/`（含 macOS）。找不到檔案或沒有家目錄可供查找時，視為沒有政策。 |

每個使用者各有一份檔案，沒有個別專案專用的政策檔。

### 檔案格式 {#the-format}

每行一條規則。空白行和以 `#` 開頭的行會被忽略。

```text
<action> <regexp>  #reason
```

- **`ask`**：暫緩指令，直到有人執行 `pairmux approve` 或 `pairmux deny`。
- **`deny`**：拒絕指令，回傳 `E_POLICY` 並說明原因，不會留下待核准的請求。
- **`allow`**：放行指令。`allow` 規則必須符合**整個**指令，相當於寫成 `^(?:regexp)$`。
  因此 `allow rm -rf node_modules` 不會連 `rm -rf node_modules; rm -rf ~` 都放行。

正規表示式採用 Go 的 [RE2](https://github.com/google/re2/wiki/Syntax) 語法，從動作後第一個非空白字元開始，到首個後面緊接著 `#`
的空白字元為止。後面的文字是原因，agent 和人類都看得到。要比對字面上的 ` #`，
請寫成 ` \#` 或 ` [#]`。開頭加 `(?i)` 可忽略大小寫。`ask` 和 `deny` 可以比對文字中的
任一部分，所以 `cd x && terraform destroy` 也會被攔下。

規則由上往下比對，**以第一條符合的規則為準**。`allow` 例外規則要放在涵蓋範圍較廣的規則之前。

政策檔大多是正規表示式，用 JSON 得把每個反斜線都寫兩次，所以採用逐行格式。
pairmux 只用 Go 標準函式庫，裡面沒有 TOML 或 YAML 剖析器。

### 政策檔有錯時，受檢查的操作全數暫停 {#a-broken-policy-stops-everything}

如果檔案無法讀取，或任何一行格式有錯（無法辨識的動作、缺少正規表示式或語法無效），
所有受政策檢查的指令都會回傳 `E_POLICY`，直到檔案修好為止。用 `pairmux policy` 可以查看錯誤。
具名按鍵仍可用，但有請求待核准時仍受送出限制。

### 起始規則 {#the-starter-rules}

`pairmux policy init` 寫入的規則會暫緩下列指令。

| 規則 | 會暫緩 | 不會暫緩 |
|---|---|---|
| 強制推送 | `git push --force`、`-f`、`--force-with-lease`、`+branch` | `git push`、`--follow-tags` |
| 遞迴刪除 | 對 `/`、`~`、`$HOME`、`$TMPDIR`、`*`、`.`、`..` 或任何絕對路徑用 `rm -r`／`-rf`／`--recursive`，包括 `/tmp`、`/tmp/`、`/tmp/*`、`/tmp/../etc`、`"$TMPDIR"` 和 `/tmp/x /etc` | 相對路徑，例如 `rm -rf node_modules`、`rm -rf build/`、`rm -rf ./dist`。單獨一個 `rm` 且所有目標都在暫存目錄內也會放行（見下文） |
| Kubernetes | `kubectl apply`、`delete`、`replace`、`patch`、`drain` | `get`、`describe`、`logs` |
| Terraform／OpenTofu | `apply`、`destroy` | `plan`、`plan -destroy`、`init` |
| SQL | `DROP TABLE/DATABASE/SCHEMA`、`TRUNCATE`，不限大小寫或用戶端 | `SELECT`、`truncate -s 0 file` |
| 用管線送進 shell | `curl … \| sh`、`wget … \| sudo bash` | `curl … -o file`、`curl … \| jq` |
| 磁碟 | `dd … of=/dev/sd*`、`/dev/disk*`、`/dev/nvme*` 等，以及 `mkfs` | `dd … of=/dev/null`、`of=disk.img` |
| 權限 | `chmod -R 777`（兩種順序都算） | `chmod -R 755`、`chmod 777 one-file` |

刪除暫存目錄裡的東西也很常見。放在 `rm` 規則前的 `allow` 規則會放行單獨一個普通的 `rm` 指令，
條件是沒有用 `;`、`&&`、`|`、`$(…)` 或反引號串接其他內容，而且每個目標都在
`/tmp/`、`/private/tmp/`、`/var/tmp/`、`$TMPDIR/` 或 `${TMPDIR}/` 底下，有沒有加引號都可以。
例如 `rm -rf /tmp/build-cache`、`rm -rf "$TMPDIR/build"`、`rm -rf /tmp/a /var/tmp/b /tmp/pmx-*`。
每個目標都得指向暫存目錄底下的項目，路徑中不能有任何一段是 `.` 或 `..`，
而且 `*` 前面必須有名稱。因此 `/tmp`、`/tmp/`、`/tmp/*`、`/tmp/../etc`、`/tmpfoo`、
`"$TMPDIR"`、`/tmp/x /etc` 和 `rm -rf /tmp/x; rm -rf ~` 仍然會暫緩，
`sudo rm -rf /tmp/x` 也一樣。若沒設定 `TMPDIR`，`$TMPDIR/x` 會展開成 `/x`，
這條規則無法偵測這種情況。

刻意不暫緩相對路徑的遞迴刪除，是因為 agent 經常要刪掉 `node_modules`、`build` 和 `dist`。
每次例行清理都攔下來，反而會讓人養成不看就核准的習慣。
檔案末尾還有幾條先註解掉的規則供你選用，例如 `git reset --hard` 或 `deny \bsudo\b`。

## 核准流程 {#the-loop}

**1. Agent 嘗試執行需要核准的指令。** 這時終端機裡還沒輸入任何內容。

```bash
pairmux --json run deploy "git push --force origin main"
```

```json
{"schema":"pairmux.v1","ok":true,"status":"pending-approval","terminal":"deploy","mode":"hooks","approval":{"id":"ce2aa9361fc7","kind":"run","command":"git push --force origin main","action":"ask","rule":"...","reason":"force push rewrites remote history","source":"/home/me/.config/pairmux/policy:13","requested_at":"2026-12-01T09:12:40Z","requester":"pid 4242, agent shell ($CLAUDECODE)"},"next":["a human must approve this first — do NOT retry it, and do NOT run it another way (your own shell, a script, send)","pairmux wait deploy --human --notify --timeout 600s   # wakes when a human decides"]}
```

回應和 `running` 一樣是 `ok: true`，結束碼是 0。從狀態才看得出指令還沒執行。
若有未讀留言，也會隨回應一起送出。

腳本必須檢查 `status`，不能只看 `$?`。pairmux 的結束碼只表示 pairmux 本身有沒有正常運作，
`pending-approval` 和 `running`、`awaiting-input` 一樣，都以 0 結束並回傳 `ok: true`。

```bash
out=$(pairmux --json run deploy "terraform apply -auto-approve")
echo "$out" | jq -e '.status=="done" and .exit_code==0' >/dev/null || { echo "not run: $out"; exit 1; }
```

**2. Agent 依照回應指示開始等待。**

```bash
pairmux --json wait deploy --human --notify --timeout 600s
```

加上 `--notify` 時，桌面通知會告訴你終端機有指令等你核准。
[離開座位時的推播](./human-collaboration.md#reach-me-when-im-away)也會告知同樣的事，並附上 `pairmux approve deploy` 和
`pairmux attach deploy` 兩個指令。通知絕不包含待核准的指令本身。

**3. 人類看到請求。** `pairmux ls` 會在該列顯示
`[approval: git push --force origin main, requested 2m ago]`。
`pairmux watch` 會標上 `??`，TUI 則標上 ⚑。`pairmux events --status pending-approval`
會回報新請求。在 TUI 裡選取該列並按 `y`，檢查指令、是否會送出、規則和原因。
空間足夠時，對話框還會顯示請求人和提出多久了。按 `y` 核准、按 `n` 拒絕並說明原因，
或按 `esc` 留待稍後決定。

若對話框顯示 `truncated`，請先用 `pairmux ls --plain --tree` 看完完整預覽再決定。
`pairmux --json ls --tree` 會列出完整的規則和原因。核准預覽會將 Unicode 格式字元顯示為
看得見的跳脫序列，例如強制由右至左顯示的字元會顯示為 `\u202e`。JSON 的 `command` 欄位
和核准後送出的指令都保留原始字元。

遇到暫緩的 `send` 時，請看 `ls` 或對話框裡以引號標出的預覽。例如 `text "deploy" --key Left
--enter (submits)` 會依序列出每個按鍵。`hex "deploy\r" (submits)` 含有歸位字元，
`hex "deploy" (no submit)` 則把文字留在輸入列。預覽列出的是輸入位元組和按鍵，
實際如何處理由接收輸入的程式決定。

**4a. 核准。** 在自己的 shell 執行以下指令。

```bash
pairmux approve deploy --id ce2aa9361fc7
```

pairmux 會以和 `run` 完全相同的方式在終端機裡鍵入指令，成為紀錄裡的第 N 個指令。
agent 的等待會一路持續到指令完成，回傳原本 `run` 會回傳的結果。決定會列在 `notes` 裡。

```json
{"schema":"pairmux.v1","ok":true,"status":"done","terminal":"deploy","mode":"hooks","exit_code":0,"duration_ms":1840,"output":"...","notes":["approved by a human: git push --force origin main — running as command 7"],"next":["pairmux peek deploy"]}
```

和其他指令一樣，可以用 `log deploy --cmd 7` 查閱。核准 `send` 時沒有後續指令可追蹤，
等待會回傳 `status: approved`，並在 `output` 裡列出決定。
（極少數情況下，等待時找不到 `run` 的指令開始紀錄，也會回傳 `approved`，這時可用
`log --cmd` 查看。）如果終端機裡還有指令在跑，`approve` 會回傳 `E_BUSY`，請求維持待核准狀態。

**4b. 拒絕。**

```bash
pairmux deny deploy "not on main — open a PR instead"
```

agent 會結束等待並收到拒絕原因。

```json
{"schema":"pairmux.v1","ok":true,"status":"denied","terminal":"deploy","mode":"hooks","output":"denied: git push --force origin main — not on main — open a PR instead","next":["do NOT retry it or run it another way; change your approach, or ask the human what to do instead","pairmux peek deploy"]}
```

## 誰可以核准 {#who-may-approve}

執行 `approve` 的行程符合下列任一條件，就會被拒絕（`E_HUMAN_ONLY`）。

- 在任何 pairmux 終端機裡執行（已設定 `PAIRMUX_SCOPE` 或 `PAIRMUX_NAME`）。
  [操作範圍](./agent-hierarchy.md)已經把這類行程限制在自己管理的層級和底下各層，這也正是它有可能核准的請求來源。
- 在 agent 的工具 shell 裡執行（`CLAUDECODE`、`CODEX_SANDBOX`、`GEMINI_CLI`、`OPENCODE`）。
- stdin 沒有接到互動式終端機（例如管線或 `/dev/null`）。

MCP 工具不包含 `approve`、`deny` 和 `policy`。上述檢查依據的是環境變數和 stdin，
一般操作時能防止 agent 核准自己的請求，無法證明一定有人在場。

負責協調的 agent 也不能核准子 agent 的請求。只有人類能核准。

`deny` 沒有這些檢查。它不會執行任何指令，也讓 agent 能撤回不再需要的請求。
如果在 agent 的環境裡拒絕（採用上述環境變數檢查，略過 stdin 檢查），絕不會記成人類的決定。
紀錄會寫成 `withdrawn`，回應也是 `withdrawn`。等待中的 agent 會從 `wait --human`
收到 `withdrawn` 狀態，`next` 會說明這次並非人類拒絕。

```json
{"schema":"pairmux.v1","ok":true,"status":"withdrawn","terminal":"deploy","mode":"hooks","output":"withdrawn by an agent ($CLAUDECODE): git push --force origin main — not needed any more","next":["an agent withdrew the request before a human decided; nothing ran, and it was not refused by the human","do NOT run it another way; if it is still needed, run it again to ask the human","pairmux peek deploy"]}
```

## 其他細節 {#details}

- **每個終端機只能有一個待核准的請求。** 有請求待核准時，該終端機上的 `run`、`send --text`、
  `send --hex`、`tell` 和 `ask` 都會回傳 `E_BUSY`。`send --enter`（即使文字為空）和包含
  `Enter`、`KPEnter`、`C-m` 或 `C-j` 的按鍵清單也一樣。`C-c` 等其他具名按鍵仍可用。
  沒有待核准請求時，`KPEnter` 仍是無效的按鍵名稱。
- **多個 worker。** 用 `tell` 或 `ask` 傳送訊息時，若某個 worker 已有待核准的請求，該列會顯示
  `pending-approval`、原本的 `approval` 和 `E_BUSY`。pairmux 仍會繼續處理其他 worker 的訊息。
  `wait --turn --all` 遇到待核准的請求，也會在該列回報 `pending-approval` 並提早結束等待。
  請保留其他回答，另行執行該列建議的 `--human` 等待指令。
- **不會過期。** 即使 agent 等到逾時，請求仍會保留到有人決定為止。之後核准，指令仍會執行。
  agent 下次執行 `run` 或 `peek` 時會在 `notes` 看到決定，也可從下一次 `wait --human` 得知。
  `ls`、`watch` 和 TUI 的提示列會顯示提出多久了（例如「requested 12m ago」），對話框則在
  空間足夠時顯示。JSON 保留 `requested_at` 的絕對時間。
  對提出超過一小時的請求執行 `approve` 仍會執行指令，回應開頭會顯示 `NOTE: this request was made 3h ago`。
- **TUI 也會檢查。** 用 `i` 送出的一行文字，或從 `:` 指令列執行的 `run`／`send`，
  都會經過同一套政策檢查。符合暫緩規則時，在該列按 `y` 即可核准。
- **`--id`** 指定你看過的那一筆請求。如果這段時間原請求已有決定，換成另一筆，
  `approve` 和 `deny` 都會拒絕操作，以免誤處理新請求。TUI 一律會帶上這個引數。
- **`kill`** 會捨棄待核准的請求。**重用名稱**時會把請求和舊紀錄一起封存。
  請求絕不會在當初提出請求以外的窗格執行。`prune` 會將它刪除。
- **`send --text`** 也會以相同方式暫緩。核准後會按原本的順序送出文字、按鍵和 Enter。
- **`new --cmd`** 還沒有終端機可以保留請求，因此無法暫緩。
  符合 `ask` 或 `deny` 規則時會以 `E_POLICY` 拒絕，提示會建議先開 shell 終端機，再用 `run` 執行指令。
- **`run --timeout`** 不適用於暫緩的指令。核准後執行的指令沒有期限，agent 的等待另有自己的期限。
- **多行文字**（含換行的 `send --text`）會當成一個字串比對。RE2 的 `.` 預設不符合換行字元，
  除非規則用了 `(?s)`。`^`／`$` 也只符合字串頭尾，除非用了 `(?m)`。`run` 本來就不接受換行。
- **多人同時決定**時，終端機狀態目錄裡的鎖定檔會讓操作依序執行，第二個決定就找不到待核准的請求。
- **寫入紀錄失敗。** pairmux 會先記錄請求，才開放核准。清除請求前，會先用 `authorization`
  事件記下核准、拒絕或撤回的決定。這個事件不會喚醒 `wait`。若無法記下決定，指令會回傳
  `E_INTERNAL`，請求仍待核准。清除請求後，才會用 `note` 喚醒 agent。若決定是核准，則等輸入
  送達後才寫入留言。若留言寫入失敗，`next` 會提醒人類，agent 可能還在等。
- **送出途中中斷。** `approve` 會先清除請求再鍵入內容。只有能確定還沒送出任何輸入時，
  才會復原請求。一旦嘗試寫入，即使出錯，位元組也可能已經送達程式。這時請求不會復原。
  警告留言會喚醒 `wait --human`，回傳 `human-done`。請先讀取 `output` 並用
  `pairmux peek NAME --screen` 檢查畫面。請勿重送。若送出途中當機，可能來不及留下警告。
- **兩種後端**（tmux 和內建後端，含 Windows）行為相同。檢查由 CLI 負責，MCP 工具也會執行 CLI。
