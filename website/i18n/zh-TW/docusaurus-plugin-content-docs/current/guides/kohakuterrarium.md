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

裝上 `pairmux-terrarium` 套件後，creature 啟動工作就可以結束這一回合，有事發生時才被叫醒，
工作執行期間不花任何 token。需要 pairmux v1.20.0 或更新的版本：

```bash
git clone --depth 1 https://github.com/treeleaves30760/pairmux
kt install ./pairmux/integrations/kohakuterrarium
```

可以先試試套件內附的 creature，直接告訴它要執行什麼：

```bash
kt ui @pairmux-terrarium/creatures/long-jobs
```

要加到你自己的 creature，就在它的 `config.yaml` 裡，除了上面的 MCP 伺服器，再加入這兩項：

```yaml
tools:
  - name: pairmux_watch
    type: package
plugins:
  - name: pairmux_keep
    type: package
```

**`pairmux_watch` 會叫醒 creature 一次。** `pairmux_run` 回覆 `running` 之後，creature 帶著終端機名稱
和回覆裡的 `cmd_id` 呼叫它：

```json
{"terminal": "train", "command_id": 1, "pattern": "Traceback|out of memory|loss=nan", "still_minutes": 10}
```

指令結束、某一行符合 `pattern`、畫面連續 `still_minutes` 分鐘沒有變化，或終端機已經不在時，
creature 會收到一則訊息。`pattern` 和 `still_minutes` 可以不填。這項設定存在 KT 的 session 裡。KT 關閉、
更新或被強制結束後，只要恢復那個 session，creature 就會得知這段期間發生的事；還在跑的工作也會繼續留意。

**`pairmux_keep` 讓工作在 KT 結束後繼續跑。** KT 會結束 MCP 伺服器啟動的所有程式，包括這一層的第一個終端機，
以及裡面所有的工作。這個 plugin 會從伺服器外面先開好第一個終端機 `home`。之後要不要結束工作由你決定：
`pairmux kill trainer`。電腦重新開機後，工作不會留下來。

不用這個 plugin 的話，請在 creature 使用之前自己開好這一層，重新開機後也要再做一次：
`pairmux new --name trainer/home`。v1.19.0 只做這一步還不夠，KT 仍會結束大部分的工作，
包括不是 macOS 內建的 Python。

如果 KT 回報這一層「was opened with tmux, which is not on this program's PATH」（從 Dock 啟動 KT 時可能
發生），表示它找不到 tmux。請在這個伺服器的設定加上
`env: {PATH: "/opt/homebrew/bin:/usr/bin:/bin"}`，資料夾以 `which tmux` 顯示的為準。

## 安全須知 {#what-to-know-about-safety}

- **在 pairmux 終端機裡執行的指令沒有限制。** 只把 pairmux 交給你也願意讓它使用不受限 shell 的 creature。
  你可以用[核准規則](./approval-policy.md)攔下指定的指令，等你決定。
- **KT 的 `sandbox` 外掛和 pairmux 不能一起用。** 這個外掛也會限制 MCP 伺服器，pairmux 碰不到自己的狀態
  資料夾，也連不到 tmux，creature 就拿不到 pairmux 工具。需要 pairmux 的 creature 請不要開這個外掛。
- **在 macOS 上，這個沙盒擋不住 pairmux 的[內建多工器](../compatibility.md)。** 它會擋住 tmux 的 socket，
  但內建伺服器執行期間，沙盒裡的指令可以連上它，在沙盒外執行東西。有使用沙盒的 creature 時，請搭配 tmux
  後端；macOS 和 Linux 只要裝了 tmux，預設就是它。
