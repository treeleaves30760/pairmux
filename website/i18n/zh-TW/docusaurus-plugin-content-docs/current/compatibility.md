---
title: 相容性
description: "依作業系統和 CPU 選擇 pairmux 版本，確認 tmux 的最低版本需求，以及哪些 agent CLI 能回報回合狀態和權限提示。"
---

# 相容性

## 作業系統與處理器架構 {#operating-systems-and-architectures}

以下各平台都有 **x86-64** 和 **ARM64** 兩種版本，GitHub 上的檔名分別標為
`amd64` 和 `arm64`。選擇 wheel 時，架構要和負責安裝的 Python 直譯器一致。

| 安裝管道 | macOS 12+ | Linux | Windows 10 1809 版以上 |
| --- | --- | --- | --- |
| PyPI wheel，含透過 uv 安裝腳本安裝 | `macosx_12_0_x86_64`、`macosx_12_0_arm64` | `manylinux_2_17_x86_64`、`manylinux_2_17_aarch64`（glibc 2.17+） | `win_amd64`、`win_arm64` |
| GitHub 發布的壓縮檔 | `darwin_amd64.tar.gz`、`darwin_arm64.tar.gz` | `linux_amd64.tar.gz`、`linux_arm64.tar.gz` | `windows_amd64.zip`、`windows_arm64.zip` |
| Homebrew cask | 兩種 tar 壓縮檔都支援 | 兩種 tar 壓縮檔都支援 | — |
| RPM | — | `linux_amd64.rpm`、`linux_arm64.rpm` | — |
| 從原始碼建置 | 兩種架構都支援 | 兩種架構都支援 | 兩種架構都支援 |

壓縮檔和 RPM 的檔名都以 `pairmux_<version>_` 開頭。安裝 wheel 需要 Python 3.9+，
執行檔本身則是用 Go 編譯的。PyPI 沒有 musllinux wheel。Linux 系統如果沒有 glibc，
可以考慮下載原生執行檔的壓縮檔，或在本機建置。如何指定版本和離線建置，請看
[在組織內部署 pairmux](./guides/administration.md)。

從 pairmux v1.0.0 起，Windows 原生版透過 ConPTY 運作。`install.ps1` 預設安裝 Windows
原生版。加上 `-Target wsl` 後，會在你選的發行版裡執行 Linux 安裝腳本，這時請看 Linux 欄。

## 終端機後端 {#terminal-backends}

在 macOS 和 Linux 上，tmux 後端需要 **tmux 3.2 以上版本**。在 `auto` 模式下，
如果沒裝 tmux，或 tmux 回報的版本太舊，新端點就會使用內建伺服器。無法辨識版本時，
pairmux 仍會試著用 tmux。執行 `pairmux doctor` 就能確認選用了哪個後端。

裝好 tmux 之後，原本由內建伺服器管理的終端機依然可以連線。如果兩個伺服器同時使用
相同的通訊端名稱，pairmux 會優先選用 tmux。要連到另一批終端機，請設
`PAIRMUX_BACKEND=builtin`。Windows 原生版一律使用內建伺服器，會拒絕
`PAIRMUX_BACKEND=tmux`。Homebrew cask 將 tmux 列為必要套件，RPM 則列為建議安裝。
若用 wheel 或安裝腳本，需自行安裝 tmux。

## Agent CLI {#agent-clis}

從 pairmux v1.12.0 起，你可以用 `pairmux new --name worker -- claude` 這類指令啟動程式。
下表的版本需求適用於 `ask` 和 `wait --turn` 用到的 [agent hook](./security.md#agent-hooks)。
即使沒有 hook，CLI 仍能在終端機裡執行。

| CLI 與啟動方式 | 回合回報 | 權限提示 | 低於最低版本或無法辨識版本時 |
| --- | --- | --- | --- |
| Unix 上的 Claude Code（`claude`） | 2.1.76+ 回報開始、結束與失敗 | 2.1.76+ 透過 `PermissionRequest` 和 `Notification` 回報 | 確定是舊版就不加 hook。版本不明時（含透過 `alc` 啟動）仍會加上 `--plugin-dir`。 |
| 在 Unix 上直接啟動 Codex（`codex`） | 0.177.3+ 回報開始、繼續、結束與中斷 | 0.177.3+ 透過 `PermissionRequest` 回報 | 舊版、無法辨識的版本及預發行版都只用 `notify` 回報已完成的回合。 |
| 在 Windows 上或透過 `alc` 啟動 Codex | 只透過 `notify` 回報已完成的回合，不檢查版本 | 無 | 只要有 `notify` 就用同一種方式回報。 |
| 在 Unix 上直接啟動 Antigravity CLI（`agy`） | 在 1.5.32 觀察到狀態變化與對話紀錄 | 在 1.5.32 觀察到等待確認的狀態。請查看畫面上的問題。 | 不檢查最低版本。CLI 必須支援 `statusLine` 設定，並且會回報這些狀態。 |

最低版本決定 pairmux 何時加上這些旗標。Claude Code 從 2.1.76 起，`--plugin-dir`
只接受一個路徑。專案在 2.1.349 和 2.1.351 觀察到這些 hook 的行為。
2026-12-17 也比對過 Codex 0.178.0 的原始碼，確認每次執行時供審查用的 hook 識別方式。
版本檢查只接受完整的 `codex-cli X.Y.Z` 正式版字串。如果新版 Codex 要你審查預期之外的
hook，請設 `PAIRMUX_CODEX_HOOKS=notify`。

在 Windows 上用 `-- codex` 啟動，就能收到回合結束通知。Windows 上的 `--cmd` 指令、
Claude Code、agy，以及透過 `alc` 啟動的 `agy` 都不會加上 pairmux hook。在 Unix 上，
單純由字面值組成的 `--cmd` 指令也可以，開頭能有變數指派、`exec` 或 `env`。
遇到管線或 shell 展開時，pairmux 會保留原指令。若寫成 `-- env …`，pairmux 看到的程式是 `env`。

## 限制 {#limits}

`new` 回應裡的 `agent.hooks: active` 表示 pairmux 已經加上旗標，這也包含只用 `notify`
的 Codex。CLI 仍有可能略過某個 hook，或顯示它不會回報的對話框。
等待逾時時，請先用 `pairmux peek worker --screen` 看過畫面再繼續輸入。

如果沒有啟用 hook，`wait --turn` 預設會改等到畫面文字連續兩秒沒變化。
`ask` 會回傳穩定下來的畫面。畫面不動，也可能是 agent 正在等你回應。
[同時等待多個終端機](cli-reference.md#wait)（英文）時，pairmux 會針對每個沒有啟用 hook 的
worker 分別判斷畫面是否穩定。因此，同一份 `gathered` 回應裡可能同時有 `turn-end` 和 `stable`。
收到 `stable` 時，請查看該 worker 的畫面確認。
