# pairmux

[English](README.md) · **繁體中文**

**當 AI agent 卡在 `ssh` 密碼、`sudo` 提示、REPL 或全螢幕程式時，你 attach 到同一個 terminal，
輸入完再交還給它，agent 就能接著做下去。**

<p align="center">
  <img src="https://raw.githubusercontent.com/treeleaves30760/pairmux/main/assets/demo/handoff.gif" alt="一段實際錄下的 terminal 畫面，分成左右兩邊。左邊是 agent：pairmux run deploy 停在密碼提示，狀態是 awaiting-input，並提醒不要輸入機密，於是 agent 執行 pairmux wait deploy --human --notify 等待。右邊是你：pairmux attach deploy 進入同一個 terminal，看到同一個密碼提示；你輸入密碼，畫面上不會顯示，部署接著完成。agent 的 wait 隨即回傳 done，並在同一個 terminal 繼續執行下一個指令。" width="100%">
</p>

pairmux 讓 coding agent 使用真正的 terminal：指令之間的 shell 狀態會保留下來，而且每個指令都會等到
真的有結果才回傳，也就是指令跑完、出現提示，或是逾時。人類可以隨時觀看任何一個 terminal，並在任何
時刻接手。agent 也能在 pairmux terminal 裡再開其他 agent，整棵樹你都能在同一個畫面上看到。

[首頁](https://pairmux.treeleaves30760.com) ·
[文件](https://pairmux-docs.treeleaves30760.com/) ·
[CLI 參考](https://pairmux-docs.treeleaves30760.com/cli-reference) ·
[更新紀錄](https://github.com/treeleaves30760/pairmux/blob/main/ChangeLog.md) ·
[PyPI](https://pypi.org/project/pairmux/)

## 安裝

```bash
uv tool install pairmux
```

```bash
brew tap treeleaves30760/pairmux
brew trust --tap treeleaves30760/pairmux   # Homebrew 7+ loads third-party casks only from trusted taps
brew install --cask treeleaves30760/pairmux/pairmux
```

```bash
curl -fsSL https://pairmux.treeleaves30760.com/install.sh | bash   # macOS / Linux
```

```powershell
irm https://pairmux.treeleaves30760.com/install.ps1 | iex           # Windows
```

第一行需要先裝好 [uv](https://docs.astral.sh/uv/getting-started/installation/)，需要時 uv 會自己
取得 Python；後兩個安裝腳本則會替你安裝 uv。裝好後用 `pairmux doctor` 檢查環境。之後以 uv 為基礎的
安裝方式（第一種和最後兩種）都能用 `pairmux update` 更新；其他安裝方式請用原本安裝它的工具更新。

如果透過 uv 安裝後找不到 `pairmux`，先用 `uv tool dir --bin` 確認執行檔目錄。
若該目錄不在 PATH，執行 `uv tool update-shell`，開一個新終端再跑 `pairmux doctor`。

pairmux 支援 macOS 12+、Linux 與 Windows 10 1809+（x86-64 和 ARM64）。tmux 不是必要的：有安裝
tmux 3.2+ 時 pairmux 會使用 tmux，否則使用內建的 terminal server（Windows 上一律如此）。
[所有安裝方式](https://pairmux-docs.treeleaves30760.com/#install)：pipx/pip、release 壓縮檔、RPM、
WSL、從 clone 安裝，以及更新政策。

## 快速開始

```bash
pairmux --json new --name demo                                 # open a terminal
pairmux --json run demo "echo hello from pairmux"              # run it, wait, get exit code + output
pairmux --json run demo "sleep 2; echo finished" --timeout 1s  # returns status=running; nothing is killed
pairmux --json wait demo --idle 800 --timeout 10s              # block until it settles, no sleep-and-guess
pairmux --json peek demo                                       # recent output and status
pairmux --json log demo --cmd 2                                # the full output of command 2
pairmux --json kill demo                                       # stop it; its history is kept
```

每個回應都是一個 `pairmux.v1` JSON envelope，帶有狀態（`done`、`running`、`awaiting-input`…）和
一份 `next` 清單，說明下一步該做什麼。拿掉 `--json` 就會得到易讀的文字輸出。

`run` 逾時後，指令仍在執行，terminal 也維持忙碌。回應裡有 `cmd_id`，請保留它。再次 `run` 會得到
`E_BUSY`，訊息會指出是哪一個指令；之後用 `pairmux wait demo --done --cmd <id>` 就能取回該指令的
結束碼和輸出，即使中間已經跑過其他指令也一樣。pairmux 不會依輸出文字判斷輸出屬於哪個指令。id 屬於單一 terminal；terminal 被 kill 後以同名重建，id 會從 1 重新開始，所以 id 只對發出它的那個 terminal 有意義。

## 把提示交給人類

agent 遇到一個不該由它回答的密碼提示。pairmux 會辨識出來，絕不建議 agent 直接輸入，agent 改為把
工作交給你：

```bash
pairmux --json new --name deploy
pairmux --json run deploy "ssh deploy@staging.internal"        # -> awaiting-input: a secret prompt
pairmux --json wait deploy --human --notify --timeout 5m       # notify you, and block
```

你在任何另一個 terminal 裡：

```bash
pairmux attach deploy                                          # type the password, detach with Ctrl-b d
pairmux --json note deploy "entered the staging password"      # optional: tell the agent what you did
```

提示一被回答，agent 的 `wait` 就會回傳（如果你留了 note，也會一併帶上），agent 便在同一個 terminal
裡繼續工作。在你自己的 terminal 執行 `pairmux ls`，會開啟一個工作階段管理介面，顯示哪些 terminal
正在等你；按 Enter 即可 attach。

<p align="center">
  <img src="https://raw.githubusercontent.com/treeleaves30760/pairmux/main/website/static/img/tui-handoff.svg" alt="TUI 中選取了 deploy：它正在等待輸入，預覽畫面顯示 sudo 密碼提示，底部提示你 attach 並回答" width="100%">
</p>

想用假的提示安全地練習一次：請看
[Human collaboration](https://pairmux-docs.treeleaves30760.com/guides/human-collaboration)。

## 什麼時候該用，什麼時候不必

- **適合用 pairmux**：互動式程式（REPL、TUI、pager、`[y/N]`、`ssh`、`sudo`）、需要在指令之間保留的
  shell 狀態（venv、export 的變數）、需要密碼或要由人即時接手的情況，以及人類也可能想看的 dev server
  或 `tail -f` log。
- **不必用**：簡短的一次性指令（`ls`、`git status`）用 agent 自己的 shell 工具就好；不需要人看的長時間
  非互動工作，交給 agent harness 的背景執行功能即可。

## 教會你的 agent

```bash
pairmux setup
```

它會找出這台電腦上的 coding agent，先列出要寫入的內容，再為每個 agent 安裝 skill；加上 `--mcp`
也會註冊 MCP server。需要 pairmux 1.8.0 以上版本。使用較舊的版本，或只想安裝 skill 時：

```bash
pairmux skill install --target all   # every supported agent whose config directory exists
```

這個 skill 會教 Claude Code、Codex、Gemini CLI、Cursor、OpenCode 和許多其他 agent 何時以及如何使用
pairmux（[支援的 agent](https://pairmux-docs.treeleaves30760.com/skills)）。MCP client 則可以改為
啟動 `pairmux mcp serve`（command 為 `pairmux`，args 為 `["mcp", "serve"]`）。前端介面和負責監督的
agent 可以用 `pairmux events` 追蹤所有 terminal
（[Integrations](https://pairmux-docs.treeleaves30760.com/integrations)）。

## 文件

請看[繁體中文文件](https://pairmux-docs.treeleaves30760.com/zh-TW/)，下列連結通往英文版。

- [入門與所有安裝方式](https://pairmux-docs.treeleaves30760.com/)
- [CLI 參考與 `pairmux.v1` envelope](https://pairmux-docs.treeleaves30760.com/cli-reference)
- [概念：terminal 後端、完成偵測、狀態與歷史紀錄](https://pairmux-docs.treeleaves30760.com/concepts)
- [資訊安全概覽](https://pairmux-docs.treeleaves30760.com/security)
- [私下通報資安漏洞](./SECURITY.md)
- [在組織內部署 pairmux](https://pairmux-docs.treeleaves30760.com/guides/administration)
- [相容性](https://pairmux-docs.treeleaves30760.com/compatibility)
- [與人類協作](https://pairmux-docs.treeleaves30760.com/guides/human-collaboration)
- [Agent 階層](https://pairmux-docs.treeleaves30760.com/guides/agent-hierarchy)與 [TUI](https://pairmux-docs.treeleaves30760.com/guides/tui)
- [用戶端中斷後接手執行中的 worker](https://pairmux-docs.treeleaves30760.com/guides/fleet-recovery)
- [Agent Skills](https://pairmux-docs.treeleaves30760.com/skills)
- [Integrations：events、`--json` 與 MCP](https://pairmux-docs.treeleaves30760.com/integrations)
- [從 APT 遷移](https://pairmux-docs.treeleaves30760.com/migrating-from-apt)
- [文件原始碼](./website/docs)
- [發布管道與待辦事項](./RELEASING.md)

## 授權

pairmux 以 [MIT 授權](./LICENSE)釋出。
