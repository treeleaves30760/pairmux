---
title: 核准政策
description: "透過 pairmux 的交接與留言機制，暫緩 agent 要執行的破壞性指令，例如強制推送或 terraform destroy，等人類核准或拒絕。"
---

# 核准政策

*適用於 v1.8.0+。* v1.7.0 和更早的版本沒有政策檔，無法辨識 `approve`、`deny` 和
`policy` 指令，`run` 和 `send` 也不會回傳 `pending-approval`。

一般交接是程式先開口詢問，例如要求輸入密碼或顯示 `[y/N]`。但許多危險指令根本不會問，
像是 `git push --force`、`rm -rf ~/projects`、`terraform destroy`、`kubectl delete`、`DROP TABLE`。
核准政策是一份簡短的規則清單。pairmux 在 `run` 鍵入指令或 `send --text` 送出文字之前會先檢查。
若符合 `ask` 規則，就先不輸入任何內容，保留指令等人類核准或拒絕。
agent 則和其他交接一樣，用 `wait --human` 等待。

建立檔案後才會啟用政策。沒有檔案時，pairmux 的行為和以前完全一樣。

## 核准政策的限制 {#what-this-is-not}

這項防護措施適用於會遵守 pairmux 指示的 agent。它沒有提供沙箱隔離，無法阻止刻意繞過規則的
agent。agent 以你的使用者身分執行，所以它可以：

- 略過 pairmux，直接用自己的 shell 工具執行指令。
- 修改或刪除政策檔，或把 `PAIRMUX_POLICY` 指向另一份檔案。
- 清除 `approve` 會檢查的環境變數。
- 把指令拆開、寫進腳本，或換一種寫法避開所有規則。

有些輸入完全不會比對：

- 人類 attach 到窗格後親自鍵入的任何內容。
- 腳本內部執行的指令。執行 `./deploy.sh` 時，只會比對 `./deploy.sh` 這串文字。
- 用 `send --key` 送出的按鍵，這類輸入不算文字。
- 程式終端機（`new --cmd`）啟動後所做的任何事。建立時會比對它自己的指令列（詳見下文）。

政策能可靠攔下的是一般操作中的失誤。例如 agent 正要在 pairmux 終端機裡鍵入強制推送的指令，
就會被攔下，必須先詢問你。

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
每次 `run` 和 `send --text` 都會回傳 `E_POLICY`，指出檔案和行號。
pairmux 絕不會退回沒有防護的執行方式。用 `pairmux policy` 可以查看錯誤。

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
會回報新請求。在 TUI 裡選取該列並按 `y`，對話框會列出指令原文、規則、原因、請求人和提出多久了。
按 `y` 核准、按 `n` 拒絕（會詢問原因），或按 `esc` 留待稍後決定。

**4a. 核准。** 在自己的 shell 執行以下指令。

```bash
pairmux approve deploy --id ce2aa9361fc7
```

pairmux 會以和 `run` 完全相同的方式在終端機裡鍵入指令，成為紀錄裡的第 N 個指令。
agent 的等待會一路持續到指令完成，回傳原本 `run` 會回傳的結果。決定會列在 `notes` 裡。

```json
{"schema":"pairmux.v1","ok":true,"status":"done","terminal":"deploy","mode":"hooks","exit_code":0,"duration_ms":1840,"output":"...","notes":["approved by a human: git push --force origin main — running as command 7"],"next":["pairmux peek deploy"]}
```

和其他指令一樣，可以用 `log deploy --cmd 7` 查閱。核准 `send --text` 時沒有後續指令可追蹤，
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

- **每個終端機只能有一個待核准的請求。** 有請求待決時，該終端機上的 `run` 和 `send --text`
  都會回傳 `E_BUSY`，避免後來的 `cd` 或 `export` 改變核准後的執行結果。`send --key` 仍可用，
  所以 agent 還是可以按 `Ctrl-C`。
- **不會過期。** 即使 agent 等到逾時，請求仍會保留到有人決定為止。之後核准，指令仍會執行。
  agent 下次執行 `run` 或 `peek` 時會在 `notes` 看到決定，也可從下一次 `wait --human` 得知。
  人類做決定的地方都會顯示提出多久了（例如「requested 12m ago」），包括 `ls`、`watch`、
  TUI 的提示列和對話框。JSON 則保留 `requested_at` 的絕對時間。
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
- **意外中斷。** 請求以原子方式寫入終端機的狀態目錄。`approve` 會先移除請求再鍵入指令，
  所以即使剛好在兩者之間當機，指令也只是沒執行，不會有重複執行的機會。鍵入失敗則會放回請求。
- **兩種後端**（tmux 和內建後端，含 Windows）行為相同。檢查由 CLI 負責，MCP 工具也會執行 CLI。
