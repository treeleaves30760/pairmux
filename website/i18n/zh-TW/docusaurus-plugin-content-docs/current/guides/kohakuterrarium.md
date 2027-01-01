---
title: KohakuTerrarium
description: "讓每個 KohakuTerrarium creature 有自己的 pairmux 終端機，能啟動跑好幾個小時的工作，並在工作完成、失敗或卡住時被叫醒。"
---

# KohakuTerrarium

[KohakuTerrarium](https://github.com/Kohaku-Lab/KohakuTerrarium)（KT）可以執行由多個 agent 組成的團隊，
這些 agent 稱為 creature。KT 內建的 shell 工具每次執行指令都會開一個新的 shell。接上 pairmux 後，
creature 的終端機會保留狀態，可以輸入文字，你也能隨時打開並接手。

本頁內容以 macOS 上的 KT 3.0.7 確認過。`--layer` 需要 pairmux v1.19.0 以上。

## 接上一個 creature {#connect-a-creature}

在 creature 的 `config.yaml` 加入 pairmux，並給這個 creature 一個層級名稱：

```yaml
mcp_servers:
  - name: pairmux
    command: pairmux
    args: ["mcp", "serve", "--layer", "trainer"]
```

每個 creature 會啟動自己的伺服器，[專屬的一層](./agent-hierarchy.md#an-agent-outside-pairmux)讓它碰不到
你的終端機，也碰不到其他 creature 的。需要共用終端機的 creature，就用同一個層級名稱。你可以從自己的
終端機看到全部：

```bash
pairmux ls --tree
pairmux attach trainer/train
```

## 跑好幾個小時的工作 {#jobs-that-run-for-hours}

**在 creature 使用之前，先由你自己開好這一層**。在你自己的終端機執行：

```bash
pairmux new --name trainer/home
```

creature 的 MCP 伺服器停止時，KT 會結束那個伺服器啟動的所有程式。如果這一層的第一個終端機是 creature
開的，終端機和裡面的工作也會一起被結束。由你先開，這一層就屬於你，KT 停止、重新啟動或關閉 session 時，
工作都會繼續跑。請讓 `home` 一直開著；電腦重新開機後要再做一次。

如果 KT 接著回報這一層「was opened with tmux, which is not on this program's PATH」（從 Dock 啟動 KT 時可能
發生），表示它找不到 tmux。請在這個伺服器的設定加上
`env: {PATH: "/opt/homebrew/bin:/usr/bin:/bin"}`，資料夾以 `which tmux` 顯示的為準。

呼叫 pairmux 工具時，要等指令有結果才會返回，這段時間 creature 不能做別的事。所以啟動工作時只給很短的
`timeout`，再用 KT 的背景執行功能來等待。

1. 用 `pairmux_new` 工具開終端機：`{"name": "train"}`，再用 `pairmux_run` 啟動工作：
   `{"terminal": "train", "command": "python train.py", "timeout": "30s"}`。
   回覆 `running` 表示工作還在繼續跑。
2. 用 KT 的 `bash` 工具等待，並設定 `run_in_background: true`：

```bash
pairmux --json wait trainer/train --done \
  --pattern 'Traceback|out of memory|loss=nan' --stable 600000 --timeout 12h
```

`trainer` 是層的名稱。接著 creature 就可以結束這一回合。當工作完成、印出上面任何一段字樣，
或畫面連續 10 分鐘沒有變化時，KT 會帶著結果叫醒它。各種結果的意思請看
[長時間執行的指令](./long-running-commands.md)。把這兩個步驟寫進 creature 的 system prompt，它才會這樣做。

背景等待則屬於 KT：重新啟動後，請叫 creature 檢查工作狀況，再重新等待。

## 安全須知 {#what-to-know-about-safety}

- **在 pairmux 終端機裡執行的指令沒有限制。** 只把 pairmux 交給你也願意讓它使用不受限 shell 的 creature。
  你可以用[核准規則](./approval-policy.md)攔下指定的指令，等你決定。
- **KT 的 `sandbox` 外掛和 pairmux 不能一起用。** 這個外掛也會限制 MCP 伺服器，pairmux 碰不到自己的狀態
  資料夾，也連不到 tmux，creature 就拿不到 pairmux 工具。需要 pairmux 的 creature 請不要開這個外掛。
- **在 macOS 上，這個沙盒擋不住 pairmux 的[內建多工器](../compatibility.md)。** 它會擋住 tmux 的 socket，
  但內建伺服器執行期間，沙盒裡的指令可以連上它，在沙盒外執行東西。有使用沙盒的 creature 時，請搭配 tmux
  後端；macOS 和 Linux 只要裝了 tmux，預設就是它。
