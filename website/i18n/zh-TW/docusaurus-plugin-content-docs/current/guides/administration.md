---
title: 在組織內部署 pairmux
description: "固定並派送 pairmux 版本，在代理伺服器後方或離線環境安裝，管理各使用者的設定和終端機紀錄，並依安裝方式升級或移除。"
---

# 在組織內部署 pairmux

每台機器選一種安裝管道，升級時沿用同一種。如果團隊規定只能用核准的版本或內部鏡像站，
請派送驗證過的 wheel、RPM 或壓縮檔，**不要執行 `pairmux update`**。
它會覆寫 uv 工具原有的固定版本和套件索引設定。

支援的平台請看[相容性](../compatibility.md)，終端機會保留哪些資料請看[資訊安全概覽](../security.md)。
請為每個人建立獨立的作業系統帳號。所有以同一使用者身分執行的 agent 都有該使用者的存取權。

## 選擇並固定版本 {#choose-and-pin-a-version}

把下文中的 `X.Y.Z` 換成組織核准的版本號。GitHub 標籤開頭有 `v`，
穩定版的 wheel 版本號和發行檔名則省略這個字母。提供給其他機器之前，請先[驗證下載的檔案](../security.md#how-to-verify-a-release)。

| 管道 | 如何安裝核准的版本 |
| --- | --- |
| uv 工具 | `uv tool install "pairmux==X.Y.Z"`。安裝 wheel 需要 Python 3.9 以上版本，必要時 uv 可以自行下載 Python。 |
| pip 或 pipx | 在專用環境裡執行 `python -m pip install "pairmux==X.Y.Z"`，或用 `pipx install "pairmux==X.Y.Z"`。 |
| 官網安裝程式 | 下載並檢查 [install.sh](https://pairmux.treeleaves30760.com/install.sh) 或 [install.ps1](https://pairmux.treeleaves30760.com/install.ps1)。執行 `bash install.sh --version vX.Y.Z --dry-run` 或 `.\install.ps1 -Version vX.Y.Z -DryRun`。拿掉試跑選項，就會用 uv 把工具安裝到固定環境。 |
| Homebrew | [tap](https://github.com/treeleaves30760/homebrew-pairmux) 只發布一個 cask，每次有穩定版標籤就會更新。若要指定確切版本，請把審核過的 cask 和雜湊值保存在自行管理的 tap 裡，或使用對應的壓縮檔。 |
| Linux RPM | x86-64 用 `sudo dnf install ./pairmux_X.Y.Z_linux_amd64.rpm`，ARM64 請把架構換成 `arm64`。套件建議安裝 tmux 3.2 以上版本。專案沒有提供 Yum 套件庫，目前也沒有 APT 套件。 |
| GitHub 壓縮檔 | 以 `pairmux_X.Y.Z_linux_amd64.tar.gz` 為例，macOS 請把作業系統換成 `darwin`，ARM64 請把架構換成 `arm64`。Windows 用 `pairmux_X.Y.Z_windows_amd64.zip` 或對應的 `arm64` 版。解壓縮後，把 `pairmux` 或 `pairmux.exe` 放進 PATH 上的目錄。 |
| 原始碼 | 派送從審核過的標籤或 commit 取出的完整工作副本。連同執行檔一起記下原始碼版本。請看[離線建置](#build-offline)。 |

若採用公開的 Homebrew cask，請先檢查 tap 再設為信任。Homebrew 7 以上版本必須執行信任步驟。
這個 cask 會安裝 tmux，並移除 macOS 加在執行檔上的隔離屬性。

```bash
brew tap treeleaves30760/pairmux
brew trust --tap treeleaves30760/pairmux
brew install --cask treeleaves30760/pairmux/pairmux
```

用日後執行 agent 的帳號檢查 `pairmux version` 和 `pairmux doctor`。
若版本和預期不符，在 Unix 上用 `command -v pairmux`、PowerShell 裡用 `Get-Command pairmux` 查明路徑。
以前裝過 Debian 套件的話，請看[從 APT 移轉](migrating-from-apt.md)（英文）。

## 代理伺服器與內部鏡像站 {#proxies-and-internal-mirrors}

透過正向代理伺服器可以連到公開的 PyPI。若要使用內部套件索引，需要換一個安裝指令。

把 wheel、RPM 或壓縮檔匯入鏡像站之前，請先[驗證下載的檔案](../security.md#verifying-a-download)。
先比對 SHA-256。若是 1.13.0 或更新的版本，還要確認 GitHub 建置來源證明中的標籤和 commit
都符合組織核准的版本。記下摘要，再確認從鏡像站下載的檔案內容完全相同。

| 操作 | 要設定什麼 |
| --- | --- |
| 終端機操作和 MCP | 使用本機通訊端和標準輸入輸出。需要網路的 agent 或程式請另外設定代理伺服器。 |
| HTTP 通知 | Go 預設的 HTTP 傳輸機制會使用 `HTTP_PROXY`、`HTTPS_PROXY` 和 `NO_PROXY`，也接受小寫變數。內部 webhook 請確認排除清單和系統信任的憑證。 |
| `install.sh`、`install.ps1` 和 `pairmux update` | 安裝腳本和更新程式會保留 `HTTP_PROXY`、`HTTPS_PROXY`、`ALL_PROXY`、`NO_PROXY` 和對應的小寫變數，以及 `SSL_CERT_FILE`、`SSL_CERT_DIR` 和 `CURL_CA_BUNDLE`。實際採用哪些變數由各下載工具決定。WSL 請在 Linux 環境裡設定。 |
| 只能連到鏡像站的機器 | 自行呼叫 uv 或 pip，指定核准的來源，或把核准的安裝檔複製到本機。升級時採用同樣的方式。 |

安裝腳本和更新程式會用 `--no-config` 執行 uv，因此會忽略 `uv.toml`。
呼叫 uv 前也會移除繼承來的 `UV_*`、`CARGO_DIST_*`、`INSTALLER_*` 和 `CARGO_HOME` 設定，
包括 `UV_NATIVE_TLS` 和 `UV_INDEX_URL`。這些工具會指定 `--default-index https://pypi.org/simple`
和 `--no-sources --no-build --no-cache`。在 WSL1 上，`install.sh` 和 `pairmux update` 會把
`--no-cache` 換成 `--cache-dir` 加上自己建立的空暫存目錄，用完就刪除，安裝失敗時再試一次；
uv 0.14 在 WSL1 上需要這樣做。下載公開的 wheel 還可能需要連到 `files.pythonhosted.org`。

官網腳本來自 `pairmux.treeleaves30760.com`，必要時能從 `astral.sh` 下載並安裝 uv。
`install.sh` 下載 uv 安裝程式，或 WSL 啟動器下載 `install.sh` 時，會用 `curl -q` 或
`WGETRC=/dev/null wget` 略過 `.curlrc` 和 `.wgetrc`。原生 Windows 用 `Invoke-WebRequest`。
uv 可能會從上游下載由它管理的 Python。更新程式則需要事先裝好 uv。
若環境不允許安裝時下載這些工具，請預先安裝核准的 uv 和 Python。

使用內部 Python 套件索引時，請直接執行 uv。換上你的鏡像站網址，並清除指向其他索引的 `UV_*` 設定。
若無法連到外網，請用已安裝的 Python 3.9 以上版本。

```bash
uv tool install --no-config --no-python-downloads --no-build \
  --default-index https://packages.example.org/simple "pairmux==X.Y.Z"
```

如果機器連不到任何套件索引，請把**適用於該機器的 wheel** 複製過去。
把 `./FILE.whl` 換成實際檔名，並選用已安裝的直譯器。第一個範例用 uv 把工具安裝到固定環境，
第二個則安裝到目前啟用的 Python 環境。

```bash
uv tool install --offline --no-index --no-build --no-python-downloads \
  --python python3 ./FILE.whl
```

```bash
python -m pip install --no-index --no-deps ./FILE.whl
```

在 Windows 上，如果裝好的 Python 不叫 `python3`，請指定它的路徑。
沒有 Python 時，可派送驗證過的 tarball 或 zip。也可以從內部套件庫提供 RPM，
或從成品儲存庫複製過去。請把 dnf 從已設定的套件庫解析出的相依套件也考慮進去。

## 離線建置 {#build-offline}

先備妥完整的原始碼目錄樹，包括 `skills/` 和其他會嵌入執行檔的檔案，以及本機的 Go 工具鏈，
版本不得低於 `go.mod` 裡 `go` 那一行（目前是 1.26.12）。下面的指令不會自動下載工具鏈，
所以較舊的修補版會停下來，並在錯誤訊息裡指出需要的版本。`go.mod` 沒有第三方模組。在 macOS 或 Linux 上，先確認 `~/.local/bin` 在 PATH 裡，
而且目標位置還沒被占用。接著在專案根目錄執行以下指令。

```bash
GOTOOLCHAIN=local GOPROXY=off CGO_ENABLED=0 go build -o pairmux ./cmd/pairmux &&
  mkdir -p "$HOME/.local/bin" &&
  install -m 0755 pairmux "$HOME/.local/bin/pairmux"
```

在 Windows PowerShell 裡依序執行以下指令，再把 `pairmux.exe` 複製到你選的目錄。

```powershell
$env:GOTOOLCHAIN = 'local'
$env:GOPROXY = 'off'
$env:CGO_ENABLED = '0'
go build -o pairmux.exe ./cmd/pairmux
```

直接用 `go build` 建置，回報的版本會是 `0.1.0-dev`。在 Unix 上，
`make build VERSION=X.Y.Z` 會把指定的版本號寫進 `bin/pairmux`。
即使寫入的版本號和發行版相同，也請保留自己的建置紀錄。

要從這份工作副本安裝 Python 套件，專案內的建置後端不需要從索引下載任何套件。
本機有工具鏈和直譯器就可以執行 `python -m pip install --no-index --no-deps .` 或
`uv tool install --offline --no-python-downloads .`，建置只適用於本機平台的開發版 wheel。
若沒有 Go 工具鏈，可將 `PAIRMUX_PREBUILT_BINARY` 設為驗證過、適用於直譯器所在平台的執行檔絕對路徑。
後端會檢查平台，再把執行檔原封不動地打包，保留執行檔自己的版本號。

## 各使用者的設定 {#per-user-configuration}

不論哪個平台，只要 `XDG_CONFIG_HOME` 是絕對路徑，就用 `$XDG_CONFIG_HOME/pairmux`。
否則 macOS 和 Linux 用 `~/.config/pairmux`，Windows 用 `%APPDATA%\pairmux`。
無法取得 AppData 時，Windows 也會改用家目錄下的路徑。

| 檔案 | 設定方式 |
| --- | --- |
| `policy` | 執行 `pairmux policy init` 產生起始規則，或放入你自己的檔案。用 `pairmux policy check "git push --force origin main"` 測試，不會真的執行指令。預設位置沒有檔案就表示沒有政策。用 `PAIRMUX_POLICY` 明確指定的檔案必須存在。詳見[核准政策](./approval-policy.md)。 |
| `notify.conf` | 每個使用者各自保管憑證。請在自己的 shell 裡執行 `pairmux notify add`，從 stdin 傳入目的地。每行一個網址或 `cmd …`。`pairmux notify` 會顯示實際生效的目的地，`pairmux notify test` 會真的發出測試通知。詳見[離開座位時的推播](./human-collaboration.md#reach-me-when-im-away)。 |

Unix 上的設定目錄請用 `0700`，檔案用 `0600`。Windows 請檢查繼承的 ACL。
指定指令作為通知目的地時，要當成可執行的程式碼來審核。
要連接 agent，請先用 `pairmux setup --mcp --dry-run` 預覽會另外修改的使用者層級 skill 與 MCP 設定。
[每次啟動時加入的 agent hook](../security.md#agent-hooks) 不需要這種安裝步驟。

## 狀態目錄和執行階段目錄 {#state-and-runtime-directories}

| 資料 | 預設位置與覆寫方式 |
| --- | --- |
| 終端機紀錄 | `PAIRMUX_STATE_DIR` 直接指定根目錄。沒設定時依序使用 `$XDG_STATE_HOME/pairmux`、`~/.local/state/pairmux`（Windows 上是 `%USERPROFILE%\.local\state\pairmux`）。 |
| Unix 內建後端的執行階段檔案 | 依序取 `$PAIRMUX_TMPDIR`、`$TMUX_TMPDIR`、`/tmp` 中第一個有值的位置，再接上 `pairmux-<uid>/`。 |
| Windows 內建後端的執行階段檔案 | `%LOCALAPPDATA%\pairmux\run` 或 `%PAIRMUX_TMPDIR%\run`。 |
| Unix 上的 tmux | `$TMUX_TMPDIR/tmux-<uid>/`，通常是 `/tmp/tmux-<uid>/`。`PAIRMUX_TMPDIR` 只會改變內建後端的位置。 |

新安裝時，請在啟動使用者 shell、agent 和 MCP client 的環境中設定本機絕對路徑。
例如，若家目錄放在網路共用空間，就在每台工作站上各提供一個私人目錄。

```bash
export PAIRMUX_STATE_DIR="/local/state/$USER/pairmux"
```

```powershell
$env:PAIRMUX_STATE_DIR = Join-Path $env:LOCALAPPDATA 'pairmux\state'
```

使用同一個端點的所有用戶端都要用同一個狀態根目錄。要搬移既有的歷史紀錄，
先完成工作並停止相關終端機，再複製整個根目錄，包含 `.sockets/`，並保留原本的私人存取權限，
然後修改所有用戶端的設定。移除舊副本前，先用 `pairmux doctor` 和 `pairmux ls --plain` 檢查。
更改變數不會搬移檔案，也不會改變執行中伺服器的紀錄路徑。

每個端點各有自己的 `.sockets/<hash>/` 目錄。更改後端、通訊端名稱或執行階段根目錄，
看到的終端機可能就換成另一批。要找原本的終端機，請用原來的設定。
內建通訊端的路徑上限為 100 位元組。路徑過長時，請選一個路徑較短且可寫入的執行階段根目錄。
在 Unix 上，內建通訊端從建立起就只限本人存取。若無法將權限設為 `0600`，伺服器就不會啟動。

**尚未在網路檔案系統上測試。** 終端機紀錄和核准用的鎖在 Unix 上使用 `flock`，
Windows 上使用 `LockFileEx`。狀態和通訊端請留在本機，限同一台主機上的同一個使用者使用。
備份終端機紀錄前請先看[資料放在哪裡](../security.md#what-is-stored-and-where)。

## 紀錄檔成長與清理 {#log-growth-and-clean-up}

長時間的建置或全螢幕程式可能讓 `raw.log` 不斷變大。超過 **256 MB**（256 MiB）時，
`run`、`peek` 和 `wait` 可能在 `next` 裡提出警告。警告不會讓記錄停止。
`pairmux doctor` 會顯示所選端點的用量。沒有排程自動清理。

刪除之前請先試跑，逐一檢查路徑。第二個指令會永久移除符合條件的歷史紀錄，七天只是範例。

```bash
pairmux prune --older-than 7d --dry-run
pairmux prune --older-than 7d
```

- `kill` 會保留歷史紀錄。要替執行中的終端機換一份新紀錄，先完成工作，用 `pairmux kill build`
  停止該終端機，再用 `pairmux new --name build` 搭配原本的選項重新建立。
  同名終端機只保留一份 `build.prev`，重用名稱就會覆蓋。還需要更早的封存檔，請先另存一份。
- `pairmux prune build --dry-run` 會列出這個名稱下將刪除的內容。終端機還在執行時，
  只有它的 `.prev` 可以清除。終端機已結束時，清理也可能移除失去上層的子層。
  若不指定名稱，就會清理整個所選端點。其他端點可視需要分別執行。
- 按時間篩選時以 `raw.log` 的修改時間為準，取不到才用目錄時間。光是新增留言不會更新紀錄檔時間。
  若有人持有紀錄寫入鎖，清理時可能會略過。對於失去上層的子層，pairmux 會把整個子層目錄當成一個單位檢查，
  連裡面較新或已上鎖的紀錄都可能刪掉。請在試跑時確認這些路徑，並逐一查看 `issues`。
- 若不想保留程式的輸出，可以考慮 `new --no-log`。請先閱讀[處理機密資訊的限制](../security.md#secrets)。

## 升級與解除安裝 {#upgrade-and-uninstall}

替換執行檔前，請先完成執行中終端機裡的工作，在 Windows 上尤其重要。
已經在跑的內建伺服器可能會繼續使用舊版本，直到它結束。升級後請確認目前用到的執行檔，
並執行 `pairmux doctor`。

| 安裝方式 | 升級 | 移除 |
| --- | --- | --- |
| uv 工具、Bash 或 PowerShell 安裝程式 | 用原本的 uv 安裝指令加上 `--reinstall` 和新版本號或 wheel，或指定新版本號重跑腳本。只在想用公開穩定版時執行 `pairmux update`。 | 在安裝該工具的環境中執行 `uv tool uninstall pairmux`。WSL 請在安裝時使用的發行版內執行。 |
| pip | 在同一個環境中執行 `python -m pip install --upgrade "pairmux==X.Y.Z"`，或用新的 wheel 檔重做本機安裝。 | `python -m pip uninstall pairmux` |
| pipx | 先移除，再用 `pipx install "pairmux==X.Y.Z"` 安裝指定版本的套件。 | `pipx uninstall pairmux` |
| Homebrew | `brew upgrade --cask treeleaves30760/pairmux/pairmux`，若自行管理 tap，請先更新 tap。 | `brew uninstall --cask pairmux` |
| RPM | `sudo dnf upgrade ./pairmux_X.Y.Z_linux_amd64.rpm`，或從自己的 RPM 套件庫部署核准的版本。 | `sudo dnf remove pairmux` |
| 壓縮檔或原生建置 | 驗證或重新建置下一版，再替換原本安裝的執行檔。 | 移除複製過去的執行檔，以及手動安裝的 man page。 |
| 從工作副本安裝的 Python 套件 | 用 `uv tool install --offline --reinstall .` 或 `python -m pip install --no-index --force-reinstall .` 重新建置新版本。 | 和上面相同，用對應的 uv 或 pip 移除指令。 |

`pairmux update` 會確認工具已透過 uv 安裝到固定環境，且版本號符合正式發行格式。
它會檢查安裝紀錄和進入點，請 uv 取得版本數字大於或等於目前版本的穩定版 wheel，
再檢查替換後的檔案。重裝同一版本會回報 `refreshed`。
沒有指定版本或鏡像站的旗標，也不保證能還原舊版。

移除執行檔後，使用者資料仍會留下。移除前請先用 `prune --dry-run` 查看，
只刪除不再需要的歷史紀錄。其餘狀態、設定、匯出的錄影檔、skill 和 MCP 註冊項目請分別檢查。
不再使用的通知憑證也請撤銷。

## 疑難排解 {#troubleshooting}

先在和 agent 相同的環境執行 [`pairmux doctor`](cli-reference.md#doctor)（英文）。它會檢查後端、狀態路徑、暫時端點上的 shell、
通知設定和自訂的提示正規表示式。腳本裡請檢查 `pairmux --json doctor` 回傳的 `status`。
即使指令成功結束，個別問題仍可能列在 `issues` 裡。若找不到某個終端機，
請比對兩個環境中的後端、通訊端名稱和目錄設定。

若內建伺服器出問題，請查看 `pairmux --json doctor` 裡的 `server_logs.current` 和
`server_logs.previous`。檔案存在時才會列出路徑。若伺服器當機，下次啟動時會把最後 1 MiB
存成 `<socket>.log.1`。若封存失敗，請到 `<socket>.log` 查看警告。此時若紀錄檔超過 4 MiB，
伺服器只會保留最後 2 MiB。

## 環境變數 {#environment-variables}

### CLI 設定 {#settings-for-the-cli}

| 變數 | 作用 |
| --- | --- |
| `PAIRMUX_BACKEND` | `auto`（預設）、`tmux` 或 `builtin`。`native` 和 `internal` 也會選用內建伺服器。新窗格通常會繼承選用的後端。 |
| `PAIRMUX_SOCKET` | 端點名稱，預設為 `pairmux`。`--socket` 優先。新窗格通常會取得自己專用的下一層端點。 |
| `PAIRMUX_STATE_DIR` | 端點狀態的根目錄。新窗格通常會收到建立時所用的根目錄。 |
| `PAIRMUX_TMPDIR` | 供內建後端存放通訊端、鎖和診斷紀錄的根目錄，請用短路徑。 |
| `PAIRMUX_SHELL` | 為新的互動式 shell 覆寫 `SHELL` 和平台預設值。 |
| `PAIRMUX_POLICY` | 明確指定政策檔的路徑，檔案必須存在。 |
| `PAIRMUX_SECRET_PROMPT_RE` | 額外用來辨認機密提示的 Go 正規表示式。無效的規則會被忽略，`doctor` 會回報問題。 |
| `PAIRMUX_CONSOLE_PROBE` | 在 Windows 上設為 `0`、`off`、`false` 或 `no`，會停用偵測提示用的主控台輔助程式。 |
| `PAIRMUX_AGENT_HOOKS` | 在執行 `pairmux new` 的環境裡設為 `0`，即可停用自動加入的 agent hook。即使使用 `--env-stdin` 也適用。 |
| `PAIRMUX_CODEX_HOOKS` | 設為 `notify` 只保留 Codex 回合結束通知。pairmux 從啟動的程式所用的環境讀取這個值。使用 `--env-stdin` 時，必須把它放進管線傳入的資料裡。 |
| `PAIRMUX_NOTIFY` | 推播目的地，以空白字元分隔。`off` 會停用所有桌面以外的通知，包括執行指令的 hook。 |
| `PAIRMUX_NOTIFY_CMD` | 發送桌面以外通知用的 shell 指令。兩個通知設定只要有一個非空，就會取代 `notify.conf`。 |
| `PAIRMUX_PEEK_AS` | 未指定 `--as` 時，供 `peek --diff` 識別呼叫端。若未設定，MCP 會替每個伺服器各指定一個。 |
| `PAIRMUX_NO_TUI` | 只要值不為空，單獨執行 `ls` 就不會開啟 TUI。 |
| `PAIRMUX_TUI_AMBIGUOUS_WIDTH` | 把寬度不明確的字元指定為 `1` 或 `2` 格，覆寫 TUI 偵測的結果。 |
| `PAIRMUX_ATTACH_HINT` | `0` 隱藏一開始的提示和 tmux 選單。`1` 表示即使有 `--quiet` 也要提示。串流模式的 attach 沒有提示。 |

### 由 pairmux 設定 {#set-by-pairmux}

請不要把這些變數寫進工作站的環境設定檔。`new --bare` 會略過平常替窗格加入的變數。
執行通知指令的 hook 會收到專用的變數，並從 stdin 收到標題和訊息。

| 變數 | 用途 |
| --- | --- |
| `PAIRMUX` | `1` 表示這是 pairmux 終端機。 |
| `PAIRMUX_NAME` | 終端機在所屬層級裡的名稱。 |
| `PAIRMUX_OWNER_SOCKET` | 擁有這個終端機並接收它回報的端點。 |
| `PAIRMUX_SCOPE` | 從終端機裡再執行 pairmux 指令時，能操作的最高層級。 |
| `PAIRMUX_STATE_NAMESPACE` | 終端機所屬端點的狀態目錄。 |
| `PAIRMUX_TERMINAL_DIR` | 這個終端機自己的狀態目錄。 |
| `PAIRMUX_BUILTIN_PANE` | 內建後端的通訊端和窗格 ID，用來偵測是否要 attach 到自己所在的窗格。 |
| `PAIRMUX_ATTACH_PARENT` | `tui` 讓 attach 知道它是從工作階段管理員啟動的。 |
| `PAIRMUX_ESC` | cmd.exe 完成標記用的跳脫字元。 |
| `PAIRMUX_BEL` | 結束 cmd.exe 跳脫序列的響鈴字元。 |
| `PAIRMUX_EOC` | cmd.exe 完成標記後的分界文字。 |
| `PAIRMUX_NOTIFY_TITLE` | 通知標題。 |
| `PAIRMUX_NOTIFY_MESSAGE` | 通知內文。 |
| `PAIRMUX_NOTIFY_TERMINALS` | 以空白分隔的終端機路徑。 |
| `PAIRMUX_NOTIFY_ATTACH` | 每行一個 attach 指令。 |
| `PAIRMUX_NOTIFY_PROJECTS` | 每行一個專案目錄名稱，只取路徑最後一段。 |
| `PAIRMUX_NOTIFY_HOST` | 通知中使用的主機名稱。 |
| `PAIRMUX_NOTIFY_TEST` | 發送測試通知時為 `1`，其餘情況省略。 |

### 安裝程式與原始碼封裝 {#installers-and-source-packaging}

| 變數 | 作用 |
| --- | --- |
| `PAIRMUX_INSTALL_DIR` | 兩個安裝腳本都用這個目錄存放執行檔，預設是使用者家目錄下的 `.local/bin`。 |
| `PAIRMUX_VERSION` | 指定 PowerShell 安裝程式要安裝的版本，或覆寫從原始碼建置的 wheel 版本。Bash 用 `--version`。用完請清除。 |
| `PAIRMUX_INSTALL_TARGET` | PowerShell 的安裝目標，預設為 `native`，也可以用 `wsl`。 |
| `PAIRMUX_WSL_DISTRO` | PowerShell 安裝程式明確指定以 WSL 為目標時，選用的發行版。 |
| `PAIRMUX_DRY_RUN` | 除了 `0`、`false`、`no` 和 `off` 以外，任何非空值都會讓 PowerShell 安裝程式只試跑。Bash 用 `--dry-run`。 |
| `PAIRMUX_PREBUILT_BINARY` | 從工作副本封裝時，指定要直接打包的執行檔絕對路徑，略過 Go 編譯。 |

<details>
<summary>專案腳本、測試與範例用的變數</summary>

以下名稱會出現在專案裡，對已安裝的 pairmux CLI 沒有設定作用。

| 變數 | 使用情境 |
| --- | --- |
| `PAIRMUX_REPO` | tap 憑證腳本，存放發行用機密值的儲存庫。 |
| `PAIRMUX_TAP_REPO` | tap 憑證腳本，目標 Homebrew 儲存庫。 |
| `PAIRMUX_IT_BACKEND` | 整合測試，選用 `tmux` 或 `builtin`。 |
| `PAIRMUX_TEST_SOURCE_INSTALL` | 封裝測試，`0` 略過從原始碼安裝，`1` 則要求備妥相關工具。 |
| `PAIRMUX_TEST_UV` | 原始碼封裝與離線更新測試用的 uv 執行檔。 |
| `PAIRMUX_TEST_PYTHON` | 離線更新測試用的 Python 執行檔。 |
| `PAIRMUX_TEST_UV_DECOY_MARKER` | 在更新程式測試中，記下是否誤用了誘餌執行檔。 |
| `PAIRMUX_TEST_REFRESH_MODE` | 在發行驗收測試中選擇要模擬的替換行為。 |
| `PAIRMUX_TEST_EVENTS_HELPER` | 選擇事件測試用的子行程。 |
| `PAIRMUX_TEST_EVENTS_ARGS` | 該事件測試子行程的引數。 |
| `PAIRMUX_TEST_EVENTS_OUT` | 該子行程的輸出檔和就緒標記檔所用的檔名開頭。 |
| `PAIRMUX_TEST_RELEASELOG_CHILD` | Windows 紀錄清理測試子行程的紀錄檔路徑。 |
| `PAIRMUX_UPDATE_TEST_CHILD` | 在更新程式測試中選擇子行程模式。 |
| `PAIRMUX_UPDATE_TEST_MARKER` | 更新程式讀完剩餘輸出的測試所寫入的檔案。 |
| `PAIRMUX_UPDATE_UV_INTEGRATION_HELPER` | uv 整合測試子行程的設定檔路徑。 |
| `PAIRMUX_UPDATE_WINDOWS_CHILD` | 在 Windows 替換測試中啟動一個會停下來等待的執行檔。 |
| `PAIRMUX_FAKE_VERSION` | Windows 安裝程式測試中，模擬執行檔回報的版本。 |
| `PAIRMUX_UV_TEST_LOG` | Windows 安裝程式測試中，模擬 uv 的程式所記下的引數。 |
| `PAIRMUX_UV_TEST_MODE` | 該模擬 uv 程式的失敗模式。 |
| `PAIRMUX_UV_TEST_PAIRMUX` | 該模擬 uv 程式複製的假執行檔。 |
| `PAIRMUX_UV_TEST_TOOLS` | 該模擬 uv 程式使用的工具目錄。 |
| `PAIRMUX_WSL_TEST_LOG` | PowerShell 安裝程式測試中，模擬 WSL 的程式所記下的引數。 |
| `PAIRMUX_WSL_TEST_MODE` | 該模擬 WSL 程式的失敗模式。 |
| `PAIRMUX_ARCH` | 下載範例裡指定發行檔架構的 shell 變數。 |
| `PAIRMUX_OS` | 下載範例裡指定發行檔作業系統的 shell 變數。 |
| `PAIRMUX_ARCHIVE` | 下載範例裡的壓縮檔名。 |
| `PAIRMUX_PACKAGE` | 下載範例裡的 RPM 檔名。 |

</details>
