---
title: 資訊安全概覽
description: "了解操作 pairmux 的 agent 能做哪些事、終端機資料存在哪裡、什麼資訊會離開這台機器，以及哪些防護措施可以信賴。"
---

# 資訊安全概覽

**同一個使用者的 pairmux 都在同一個信任範圍內。** 操作終端機的 agent 和人類都可以在同一個
執行中的終端機裡讀取和輸入內容。如果你不願意讓某個程式存取這個帳號的 shell 和檔案，
請用另一個帳號或在隔離環境裡執行。

如要通報安全漏洞，請依照[安全政策](https://github.com/treeleaves30760/pairmux/blob/main/SECURITY.md)的說明辦理。

## 誰能做哪些事 {#who-can-do-what}

pairmux 是在本機執行的 CLI。兩次呼叫之間，由 tmux 或 pairmux 內建伺服器這類多工器
維持終端機運作。即使 detach 或等待逾時，程式仍會繼續執行。

| 角色 | 能做的事 |
| --- | --- |
| 你 | 查閱終端機紀錄或即時畫面、attach、輸入內容、核准或拒絕暫緩的輸入、停止終端機、刪除歷史紀錄。attach 後，你和 agent 共用同一行輸入。 |
| 操作終端機的 agent | 透過 CLI 或 MCP 工具啟動程式、執行指令、讀取輸出、送出輸入和停止終端機。你登入後，它可以繼續使用已通過身分驗證的工作階段。 |
| 終端機中的程式 | 以啟動者的帳號權限執行，取得窗格的環境、讀取你鍵入的內容，並決定要印出什麼。它能顯示誤導你的提示，也可能印出機密資訊。 |
| 本機其他使用者 | 能存取什麼取決於檔案系統權限和存取控制清單（ACL）。能連上伺服器通訊端的人就能控制它的終端機。能讀取狀態目錄的人就能看到保留下來的歷史紀錄。 |

預設情況下，從終端機裡執行 pairmux 的程式會拿到下一層的通訊端和 `PAIRMUX_SCOPE`。
CLI 只允許它操作自己管理的層級和底下各層。`pairmux report` 可以往上回報，
把留言送到程式自己所在的終端機。這套[階層架構](./guides/agent-hierarchy.md)能幫助願意配合的 agent 避免操作錯終端機。
以你的身分執行的行程仍可更改自己的環境或直接使用通訊端。

## 資料放在哪裡 {#what-is-stored-and-where}

### 終端機狀態 {#terminal-state}

狀態根目錄優先採用 `PAIRMUX_STATE_DIR`，其次是 `$XDG_STATE_HOME/pairmux`，
最後才用 `~/.local/state/pairmux`，macOS 和 Windows 也一樣。如果沒有家目錄，
最後一種路徑會以目前目錄為基準。請指定本機私人磁碟上的絕對路徑。

每個終端機通常各有一個目錄 `<root>/.sockets/<hash>/<name>/`。其中的 SHA-256 雜湊值用來識別
後端的端點，包括通訊端位置。這樣能區隔同名終端機，並不會隱藏資料。
端點目錄裡的 `.locks/` 也會保存名稱的預留資訊，另外還可能有 shell 整合用的
`shim-bash.rc` 或 `shim-zsh/`。使用慣常的預設 tmux 端點，仍能讀取直接放在根目錄下的舊紀錄。

| 終端機目錄裡的檔案或目錄 | 內容 |
| --- | --- |
| `raw.log` | 原始輸出位元組，包括跳脫序列，以及終端機或程式回顯的任何內容。內建伺服器也能在 `raw.timing` 記下輸出時間。 |
| `index.jsonl` | 事件，包括 `run` 指令文字、位移量、結束碼、留言、核准請求與決定、回合預覽和權限提示。一般的 `sent` 事件會記下輸入形式，例如 `text+enter`。 |
| `meta.json` | 名稱、窗格、終端機裝置、shell、工作目錄、通訊端、建立時間、模式、紀錄和 agent hook 設定。有結束紀錄時會存在 `exit.json`。 |
| `turns/` | agent 的最終訊息，以 Markdown 儲存。寫入訊息時只保留最近 200 份檔案，較舊的會刪除。索引裡仍可能留有預覽。 |
| `approval.json` | 一筆待核准請求，含暫緩的文字原文或 `--hex` 的原始位元組、相關按鍵、Enter 旗標、規則、請求人、時間、窗格和請求 ID。做出決定後會清除這個檔案。 |
| `peek/` | `peek --diff` 依呼叫端分別儲存畫面各列，最多保留 16 份比較基準。超過 30 分鐘視為過期，但時間到了不會刪檔。 |
| 其他檔案 | 寫入、送出和核准用的鎖、hook 檔和標記，以及限制通知頻率的 `push.stamp`。tmux 後端還會用 `.pane-env` 暫存啟動環境。 |

在 Unix 上，pairmux 以 `0700` 建立狀態目錄，以 `0600` 建立紀錄、鎖、回合、hook 和核准檔案。
`new` 也會把終端機目錄的權限設為 `0700`。請自行檢查既有的目錄和檔案。
開啟終端機紀錄時，不會重設所有既有權限。Windows 使用者請檢查狀態和設定目錄樹繼承的 ACL。
下文提到的特殊 DACL 只適用於內建後端的執行階段目錄。

**終端機紀錄沒有自動到期機制，也沒有大小上限。** `kill` 會保留紀錄，並嘗試移除已儲存的畫面
和待核准請求。沿用已結束終端機的名稱時，舊目錄會移到 `<name>.prev`，取代上一次的封存。
請用 [`prune`](./guides/administration.md#log-growth-and-clean-up) 刪除保留的狀態。另行匯出的檔案、備份和 agent 自己的歷史紀錄都不會跟著刪除。

### 通訊端與設定 {#sockets-and-configuration}

預設通訊端名稱是 `pairmux`。`--socket` 會覆寫 `PAIRMUX_SOCKET`。

| 位置 | 如何選擇和保護 |
| --- | --- |
| Unix 上的 tmux | pairmux 呼叫 `tmux -L <name>`。tmux 在 `$TMUX_TMPDIR/tmux-<uid>/` 或 `/tmp/tmux-<uid>/` 下管理通訊端。 |
| Unix 上的內建後端 | 依序取 `$PAIRMUX_TMPDIR`、`$TMUX_TMPDIR`、`/tmp` 中第一個有值的位置，再接上 `pairmux-<uid>/`。建立時權限為 `0700`。用戶端和伺服器都會確認目錄屬於目前的使用者，而且群組和其他人都無權存取。通訊端從建立起就只限本人存取。若無法將權限設為 `0600`，伺服器就不會啟動。 |
| Windows 上的內建後端 | `%LOCALAPPDATA%\pairmux\run` 或 `%PAIRMUX_TMPDIR%\run`。建立時使用受保護的 DACL，授予目前使用者和 SYSTEM 完整存取權。若目錄已存在，pairmux 會確認擁有者是目前使用者或權杖的預設擁有者，從 1.13.1 起，還會拒絕空的 DACL，以及允許目前使用者、權杖預設擁有者、SYSTEM 與 `BUILTIN\Administrators` 以外對象存取的項目。 |
| 使用者設定 | 優先用 `$XDG_CONFIG_HOME/pairmux`（環境變數必須設為絕對路徑）。否則在 Windows 上優先用 `%APPDATA%\pairmux`，其餘情況用 `~/.config/pairmux`。 |

內建後端的目錄會為每個端點存放一個 `.sock` 通訊端、`.lock` 和 `.start` 鎖，以及一份 `.log` 診斷紀錄。
Unix 上的鎖定檔和紀錄檔建立時權限為 `0600`。連續約 30 秒沒有終端機也沒有用戶端連線時，
伺服器會結束，通常也會移除通訊端、鎖和目前的紀錄檔。若伺服器當機，下次啟動時會把
最後 1 MiB 存成 `.log.1`。正常結束時會保留這份封存檔。若封存失敗，伺服器會提出警告並保留
目前的紀錄檔，超過 4 MiB 時只保留最後 2 MiB。`pairmux doctor` 會列出這兩個檔案中實際存在的路徑。
Windows 的主控台偵測程式也會在系統暫存目錄的 `pairmux-console` 底下快取讀取結果。

`pairmux policy init` 建立 `policy`。`pairmux notify add` 會寫入 `notify.conf`，
裡面可能有憑證和 shell 指令。兩個指令在 Unix 上都會以 `0700` 建立缺少的目錄，
以 `0600` 建立檔案。`notify add` 也會把既有檔案的權限設為 `0600`。請妥善保管這份檔案。

## 機密資訊 {#secrets}

- **避免記錄程式輸出。** 建立程式終端機（`--cmd` 或 `-- program`）時可用
  `pairmux new --name login --no-log -- ssh staging`。`raw.log` 會保持空白。
  agent hook 仍會記錄事件，但會省略回覆與權限提示的文字，也不寫回合檔案。
  你仍可 attach 或執行 `pairmux peek login --screen`。沒有紀錄時，`peek` 會略過提示偵測。
  中繼資料、留言、暫緩的輸入和程式自己的紀錄仍可能含有敏感資料。
  在 `--no-log` 終端機上，`peek --diff` 會像 `--screen` 一樣回傳目前畫面，不會寫入比較基準（1.13.1 或更新的版本；更早的版本仍會儲存）。
  **其他涉及敏感資料的畫面仍請避免用 `peek --diff`**，因為它會儲存比較基準。
- **限制傳入的環境變數。** `new --env-stdin` 會從管線讀取以 NUL 分隔的 `KEY=VALUE` 資料，
  作為基礎環境，避免把值放到 pairmux 指令列上。內建後端透過本機通訊端傳送。
  tmux 使用權限為 `0600` 的 `.pane-env` 檔案，窗格輔助程式啟動時會讀取並刪除它。
  啟動過程若中斷，檔案可能會留下來。程式和探測 agent 版本的行程都能讀取這些值。
  `--bare` 會略過平常替窗格加入的變數，保留繼承來的變數。
  搭配 `--bare --env-stdin` 傳入空的變數清單時，程式會以空環境啟動（Windows 在缺少 `SYSTEMROOT` 時仍會補上）。1.13.1 之前，macOS 和 Linux 的內建後端會讓程式繼承伺服器的環境；由舊版啟動的伺服器結束之後，修正才會生效。
- **讓人類處理憑證。** 執行中的終端機靜下來時，pairmux 會檢查是否正在關閉回顯的情況下讀取整行，
  也會尋找 `Password:` 或 `OTP:` 等用詞。在 Windows 上還能偵測主控台輸入模式。
  可用 `PAIRMUX_SECRET_PROMPT_RE` 擴充用詞。辨認出機密提示時會回報 `awaiting-input`，
  並建議等待。agent 可以執行 `pairmux wait deploy --human --notify`。
  請親自確認程式和連線目的地，再執行 `pairmux attach deploy` 到窗格裡作答。
  偵測可能漏掉提示，也不會停用 `send`。詳見[與人類協作](./guides/human-collaboration.md)。
- **每次匯出都要檢查。** [匯出](./guides/export-replay.md)成 cast 或 HTML 時，預設會遮蔽辨認出的憑證、密碼類提示的答案，
  以及執行匯出那台機器的家目錄、使用者名稱和主機名稱。用 `--redact RE` 加入比對規則。
  `--keep-identity` 會保留身分資訊，`--no-redact` 則完全關閉遮蔽。
  單獨出現的密碼、客戶資料或只重畫一部分的權杖仍可能保留下來。
  即使 `PAIRMUX_SECRET_PROMPT_RE` 包含擷取群組，匯出時仍會遮蔽提示後方的答案（1.13.1 或更新的版本；更早的版本請改用非擷取群組）。
  遮蔽只影響匯出檔，原本的終端機紀錄會完整保留。

## 網路行為 {#network-behaviour}

pairmux 不會傳送遙測資料，也不會開啟 TCP 或 UDP 監聽埠。終端機伺服器使用本機的
Unix domain socket，Windows 上則使用 AF_UNIX。`pairmux mcp serve` 從 stdin 讀取 JSON-RPC，
把回應寫到 stdout。只讓你信任、願意交付終端機控制權的用戶端存取這個行程。

| 何時 | 可能送出哪些資訊或連到哪裡 |
| --- | --- |
| `wait --notify` 或 `notify test` | 由本機輔助程式發桌面通知。若有設定，也會以 HTTP(S) POST 傳到 ntfy、Slack、Discord、Telegram、Bark 或通用 webhook 目的地，或執行本機 shell 指令。 |
| `pairmux update` | 執行 uv，透過 `https://pypi.org/simple` 從公開的 PyPI 取得 wheel。下載時可能連到 `files.pythonhosted.org`。pairmux 不會定期檢查更新。 |
| 官網安裝程式 | 來自 `pairmux.treeleaves30760.com` 的腳本使用相同的 PyPI 來源。如果沒有 uv，會下載 `https://astral.sh/uv/install.sh` 或 `install.ps1`。uv 也可能下載 Python。 |

推播可能透露主機、終端機路徑、專案目錄的最後一段名稱，以及如何 attach 或核准。
內容不含窗格輸出、提示文字或暫緩的指令。HTTP 傳送使用 Go 預設的傳輸機制，會讀取
`HTTP_PROXY`、`HTTPS_PROXY` 和 `NO_PROXY` 或對應的小寫變數。雖然接受明文 HTTP 目的地，
仍請使用 HTTPS。`PAIRMUX_NOTIFY=off` 會關閉桌面以外的推播，包括執行指令的目的地，
桌面通知仍可使用。

**通知的限制。** `notify add` 是給人類用的，會檢查和 `approve` 相同的 agent 環境標記，
並接受管線輸入。agent 可以執行 `notify test` 和 `wait --notify`。
只要 `PAIRMUX_NOTIFY` 或 `PAIRMUX_NOTIFY_CMD` 不是空值，這次執行就會改用變數設定，
取代 `notify.conf`。因此，能控制自身環境的 agent 不必修改檔案，就能向自選目的地發出 HTTP POST
或執行 `cmd` 目的地指定的指令。

agent、shell、通知指令、套件管理員和你啟動的程式各有自己的網路存取權。
安裝程式的限制請看[代理伺服器與內部鏡像站](./guides/administration.md#proxies-and-internal-mirrors)。

## Agent hook {#agent-hooks}

遇到認得的 agent，`new` 可以先用 `--version` 執行它的 CLI，再為這次啟動加入引數。
每個 hook 都會呼叫 `pairmux hook <tool> <event> --dir <terminal-dir>`。
pairmux 只會在該終端機的狀態目錄內寫入 hook 檔案與回合紀錄，不會修改你的 agent 設定。
用 `pairmux setup` 安裝 skill 或註冊 MCP 是另外的操作，變更會保留。

| Agent | `new` 加入的內容 |
| --- | --- |
| Claude Code | `--plugin-dir <terminal-dir>/claude-plugin`，內含 `.claude-plugin/plugin.json` 和 `hooks/hooks.json`。原有的 `--settings` 和 `--plugin-dir` 旗標都會保留。事件有 `UserPromptSubmit`、`Stop`、`StopFailure`、`PermissionRequest` 和 `Notification`。`PostToolUse` 和 `PostToolUseFailure` 用來確認提示後是否已恢復執行。 |
| Codex | 加入 `-c check_for_update_on_startup=false` 和 `-c notify=[…]`，在回合完成時執行 `pairmux hook codex notify --dir <terminal-dir>`。若 `$CODEX_HOME/config.toml` 或 `~/.codex/config.toml` 已在最上層設定 `notify` 程式，也會透過 `--then` 把相同資料傳給它。若指令列明確指定 `notify` 或設定檔無法讀取，就不會加入這些引數。 |
| 使用原生 hook 的 Codex | 另外為 `UserPromptSubmit`、`PermissionRequest`、`PostToolUse`、`Stop` 和 `Interrupt` 加入 `-c hooks.<event>=[…]`。`-c hooks.state={…}` 透過 SHA-256 雜湊值，只把這五個透過工作階段旗標傳入的定義標成已審核，且只對這次執行生效。不會把審核結果寫進 `config.toml`。在指令列設定 `hooks` 或 `hooks.*` 時，只保留 `notify` 整合。 |
| Antigravity CLI（`agy`） | 透過 `--settings` 的行內 JSON 加入 `statusLine` 指令，執行 `pairmux hook agy statusline --dir <terminal-dir>`，並設為 `stack_with_default: true`。pairmux 會檢查傳入的設定和 `~/.gemini/antigravity-cli/settings.json`。已有狀態列或設定無法讀取時就不加入。hook 會讀取 agy 的對話紀錄，取出最後的回覆。 |

即使指定 `--no-log`，Codex 的通知內容仍會透過行程引數傳送。如果你傳給 agy 一份設定檔，
合併 hook 時也會把當下的設定放到指令列上。能存取這些引數的其他行程都能讀到內容。

只想停用一次時，用 `new --no-agent-hooks`。也可以在執行 `pairmux new` 的環境中設定
`PAIRMUX_AGENT_HOOKS=0`。`--bare` 也會略過 hook，除非加上 `--agent-hooks`。
這時仍會保留主程式原本的引數，因此以 bare 模式啟動 agy 並自備 `--settings` 時，不會加入 hook。

若只想保留 Codex 回合結束通知，請在啟動的程式所用的環境裡設定 `PAIRMUX_CODEX_HOOKS=notify`。
使用 `--env-stdin` 時要透過管線傳入這筆設定。對於 Unix 上能辨認的 `--cmd` 指令列，
pairmux 也會先套用開頭的變數指派和 `env -u` 指定的移除操作，再讀取這個設定。
平台與版本規則請看[相容性](./compatibility.md)。

## 核准與政策 {#approvals-and-policy}

每個使用者可以自行決定是否建立 `policy` 檔。每行包含 `ask`、`deny` 或 `allow`、
一個 Go 正規表示式，以及選填的 `# reason`。每段受檢查的文字都以第一條符合的規則為準。
`deny` 會以 `E_POLICY` 拒絕輸入，`ask` 則暫緩輸入，等人決定。只有 `allow` 要求整段文字完全符合。
沒符合任何規則就放行。檢查十六進位輸入時，任一行符合 `deny` 就會拒絕整次呼叫。
沒有 `deny` 時，只要有一行符合 `ask` 就會暫緩整次呼叫。`allow` 只放行符合的那一行。檔案格式有誤、讀取失敗，
或 `PAIRMUX_POLICY` 明確指定的檔案不存在時，需要檢查政策的操作都會停止。

<!-- policy-coverage -->

pairmux 會檢查 `run`、非空的 `send --text`、單次 `send --hex` 中每行可列印的文字，
以及 `tell` 和 `ask` 加入開場說明前的訊息。啟動程式時也會檢查 `new --cmd` 的指令列或
`new --` 後依 shell 規則加上引號的引數。符合 `ask` 或 `deny` 都會拒絕啟動，且不會回收已結束的終端機或覆寫其封存紀錄。規則不比對
具名按鍵，也不檢查 attach 後親自鍵入的內容。pairmux 不會把分次呼叫送出的文字拼成一條指令。

有請求待核准時，這個終端機會擋下後續的 `run`、`send --text`、`send --hex`、`tell` 和 `ask`，
也會擋下 `--enter` 及包含 `Enter`、`KPEnter`、`C-m` 或 `C-j` 的按鍵清單。`C-c` 等其他按鍵仍可用。
對於暫緩的 `send`，`ls` 和 TUI 會以引號標出文字或位元組，依序列出按鍵，並顯示最後是否
加按 Enter，以及這筆輸入是否會送出。

`pending-approval` 表示有請求待核准。一次傳給多個終端機時，若該列還有 `E_BUSY`，表示
原本就有待核准的請求，這次的新訊息遭到拒絕。agent 用 `pairmux wait deploy --human` 等待。
請在你自己的互動式 shell 中查看 `pairmux --json ls`，再用 `pairmux approve deploy --id REQUEST_ID`
或 `pairmux deny deploy --id REQUEST_ID` 做決定。在 TUI 裡可以選取該列，按 `y` 檢視，
再按 `y` 或 `n` 決定。核准後會把保存的輸入送到原本的窗格。從 1.13.1 起，被扣住的 `tell` 或 `ask` 會照 `tell` 原本的方式送出：`approve` 會再確認 agent 有空、補上第一則訊息的說明、把訊息一次貼上，而且只有在輸入框裡看得到貼上的內容時才按 Enter。拒絕則會捨棄。
agent 也可以用 `deny` 撤回請求。請求不會過期，核准前請先確認終端機目前的情況。
詳見[核准政策](./guides/approval-policy.md)。

## 檢查已知漏洞 {#checks-for-known-vulnerabilities}

pairmux 只使用 Go 標準函式庫。每次有人提出或更新 pull request、推送到 `main` 時，
[govulncheck](https://github.com/treeleaves30760/pairmux/blob/main/.github/workflows/govulncheck.yml) 都會依據 Go 漏洞資料庫檢查原始碼，另外每週也會掃描一次。
掃描時會根據 `go.mod` 選用 Go 版本，涵蓋 macOS、Linux 和 Windows 的 amd64 與 arm64 版本，
也會檢查帶有 `integration` 建置標籤的測試。

如果程式碼可能呼叫已知有漏洞的函式或方法，掃描就會失敗。若匯入了受影響的套件，
但找不到呼叫路徑，掃描紀錄也會列出來。這項檢查涵蓋程式用到的標準函式庫，
不會檢查編譯器本身，也查不到資料庫尚未收錄的漏洞。掃描結果不適用於以其他 Go 版本建置的執行檔。

## 如何驗證發行檔 {#how-to-verify-a-release}

[發行工作流程](https://github.com/treeleaves30760/pairmux/blob/main/.github/workflows/release.yml)會用 commit 雜湊值固定 GitHub Actions 的版本。
收到版本標籤時，工作流程會執行檢查，並用 [GoReleaser](https://github.com/treeleaves30760/pairmux/blob/main/.goreleaser.yaml) 搭配 `CGO_ENABLED=0` 建置一次。
驗證時會比對壓縮檔內容和建置出的執行檔，並檢查 RPM 的檔案清單與 SHA-256 檢查碼。
接著用同一批執行檔製作六個 wheel，檢查各自的 `RECORD` 項目。
發布前會執行 Linux x86-64 wheel，並測試保存下來的 Windows x86-64 wheel 和 zip。
發布作業直接使用已保存的產物，不會重新建置。從 1.13.0 起，工作流程會先透過
GitHub Actions 為壓縮檔、RPM、`checksums.txt` 和 wheel 簽發建置來源證明，再建立 GitHub 發行草稿。
接著把 wheel 上傳到 PyPI、正式發布這一版，最後在標籤為穩定版時更新 Homebrew cask。

### 驗證下載的檔案 {#verifying-a-download}

請從**同一版** [GitHub release](https://github.com/treeleaves30760/pairmux/releases) 下載壓縮檔或 RPM 和 `checksums.txt`。
解壓縮或安裝之前，先計算摘要，找到檔名完全相同的那一列，逐一比對全部 64 個十六進位數字。
找不到該列或摘要不同就請停止。把 `FILE` 換成下載的檔名。

| 平台 | SHA-256 指令 |
| --- | --- |
| macOS | `shasum -a 256 FILE` |
| Linux | `sha256sum FILE` |
| Windows PowerShell | `Get-FileHash -Algorithm SHA256 -LiteralPath .\FILE` |

清單涵蓋四個 tarball、兩個 zip 和兩個 RPM。若下載的是 wheel，請比對 PyPI 為該檔案公布的
SHA-256，或組織核准該檔案時另外記下的摘要。
如果有人同時換掉檔案和檢查碼，兩者還是可能相符。

若下載的是 **1.13.0 或更新的版本**，請用 [GitHub CLI](https://cli.github.com/manual/gh_attestation_verify) 驗證下載的原始檔案。
壓縮檔、RPM 或 wheel 都要在解開之前驗證。也可以驗證 `checksums.txt` 本身。

```sh
gh attestation verify FILE --repo treeleaves30760/pairmux
```

`--repo` 會核對來源儲存庫。若也要指定發行工作流程、標籤和 commit，
請把 `vX.Y.Z` 和 `COMMIT_SHA` 換成已核准的標籤和完整的 commit 雜湊值。

```sh
gh attestation verify FILE --repo treeleaves30760/pairmux \
  --signer-workflow treeleaves30760/pairmux/.github/workflows/release.yml \
  --source-ref refs/tags/vX.Y.Z --source-digest COMMIT_SHA
```

驗證失敗就請停止。加上這些選項後，驗證通過表示這個儲存庫的發行工作流程在該 commit
建置了檔案，並為這份檔案的摘要簽發證明。這無法保證原始碼沒有錯誤，
也無法保證套件管理工具下載的檔案內容完全相同。

- **PyPI**：直接驗證下載的 wheel。請確認要安裝或散布的 wheel 的 SHA-256 和通過來源驗證的 wheel 摘要相符。
- **Homebrew**：以通過驗證的發行版 tarball 的 SHA-256 為準，核對 cask 中對應平台的 `sha256`
  和 Homebrew 實際下載的 tarball 雜湊值。

## 限制 {#limits}

- 操作範圍與核准機制是給願意配合的 agent 用的防護措施。pairmux 不會用沙箱隔離行程。
  `approve` 會確認 stdin 可互動，並檢查 pairmux 和已知 agent shell 的環境標記。
  這些檢查無法證明在場的人是誰。同一帳號下的行程可以更改標記、修改政策、使用其他 shell，
  或執行 pairmux 看不到內容的腳本。
- 終端機紀錄以明文儲存，該帳號可以修改，不適合當成防竄改的稽核紀錄。
  交接不會隱藏回顯的輸入，也不會阻止旁觀或在登入後撤銷存取權。
- [發行流程](https://github.com/treeleaves30760/pairmux/blob/main/RELEASING.md)沒有另外提供個別檔案的簽章或軟體物料清單（SBOM）。
  macOS 執行檔未經公證，cask 會移除檔案的隔離屬性。

## 團隊安全檢查清單 {#team-hardening-checklist}

- 透過作業系統帳號或隔離環境，區隔不同使用者和不受信任的工作負載。
- 固定使用已核准的版本，另存一份摘要。限制執行檔和設定的寫入權限。
- 檢查狀態目錄、執行階段目錄和備份的權限。排定檢查與清理時間。
- 限制繼承的憑證。需要時交給人類處理，匯出檔分享前先檢查。
- 檢查 agent hook 和通知目的地。用 `pairmux policy check` 測試政策規則。
