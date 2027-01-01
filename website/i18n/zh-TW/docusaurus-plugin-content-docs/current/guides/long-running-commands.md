---
title: 長時間執行的指令與逾時
description: "執行建置、測試等費時的指令，免去反覆 sleep 的麻煩。學會搭配 run、wait 和 peek，選擇逾時長度、等待特定輸出，並搜尋大型紀錄。"
---

# 長時間執行的指令與逾時

記住一個原則：**絕對不要在 pairmux 管理的終端機外面用 `sleep` 猜指令要跑多久。**
指令跑完、畫面停在可辨識的提示，或等待逾時，`pairmux run` 就會回傳。到了期限仍沒看到
完成訊號時，`run` 會讓指令繼續執行，回傳 `status: running`，並用結構化欄位告訴你怎麼接著做。
如果 agent 中斷時還有好幾個 worker 正在忙，重試前請先看[用戶端中斷後接手執行中的 worker](./fleet-recovery.md)。

## 操作流程：run → wait → peek {#the-pattern-run--wait--peek}

```bash
# 1. 終端機只要建立一次，之後就能在裡面執行指令。
pairmux --json new --name build
pairmux --json run build "echo hello world"
```

如果在期限內完成，你會直接拿到結果。

```json
{"schema":"pairmux.v1","ok":true,"status":"done","terminal":"build","mode":"hooks","exit_code":0,"duration_ms":101,"output":"hello world"}
```

接著試一個執行時間固定、刻意跑得比較久的範例。這幾次 `sleep` 都是受管程式的一部分，
agent 本身不用睡一陣子再輪詢。這次 `run` 只會等一秒。

```bash
pairmux --json run build 'for step in 1 2 3; do echo "step $step"; sleep 1; done' --timeout 1s
```

如果到期時指令還沒完成，也沒偵測到提示，`run` 就會回傳 `status: running`
（這是正常結果），附上目前最後幾行輸出和後續步驟。最後幾行會顯示哪一步取決於時間點，
以下是 hooks 模式的一個典型結果。

```json
{"schema":"pairmux.v1","ok":true,"status":"running","terminal":"build","mode":"hooks","output":"step 1","next":["pairmux peek build","pairmux log build --cmd 2"]}
```

```bash
# 2. 等到終端機進入下一個可以採取行動的狀態。
pairmux --json wait build --idle 800
```

```json
{"schema":"pairmux.v1","ok":true,"status":"idle","terminal":"build","mode":"hooks","next":["pairmux peek build","pairmux run build \"...\""]}
```

```bash
# 3. 隨時都能查看。peek 只讀取資料，不會阻塞。
pairmux --json peek build
```

範例最後進入 `idle`，但 `wait --idle` 也可能回傳 `awaiting-input`、`dead` 或 `timeout`。
請讀取回傳的 `status`，再依照 `next` 欄位的提示操作。

如果你要的是指令的結束碼和輸出，請用 `wait build --done`。指令完成時會回傳 `status: done`。
如果開始等之前指令就已經完成（用 `send` 回答提示後常是如此），而且還沒有任何 `run` 或
`wait` 回報過結果，也會收到相同狀態，但這種事後回報沒有 `duration_ms`。
等待時會記下指令結束的事件，因此指令完成後才開始的 `wait --done`，只有第一次能拿到該結果，
之後就會等待下一個指令。指令完成當下已經在等的呼叫則都能收到結果。

如果 `run` 回傳時，`build` 和 `test` 都還在執行，可以用 `pairmux wait build,test --done --all`
一次收齊兩個指令的執行結果。即使最外層的狀態是 `gathered`，也請逐一檢查 `results` 裡的 `exit_code`。
已經收到 `done` 回應的指令就不用再等。若等待逾時或有終端機結束，建議的等待指令只會包含
還沒收到結果的指令。

## 怎麼選擇逾時長度 {#choosing-a-timeout}

`--timeout` 使用 Go 的時間長度格式（`30s`、`2m`、`1h`）。請依你願意*等多久*來設定，
指令本身可以跑得更久。`run` 逾時會回傳 `status: running`，`wait` 逾時則回傳
`status: timeout`。兩者都不會終止受管指令。實用的做法是第一次 `run` 只等一小段時間，
再依需要為後續每次 `wait` 設定期限。

## 等待特定訊號 {#waiting-for-a-specific-signal}

沒有輸出不代表已閒置。正在休眠或等候 I/O 的指令仍是 `running`，等待會持續到逾時為止。
有時你關心的並非指令何時*結束*，例如開發伺服器根本不會自行結束。這時可以等某段輸出出現。

`wait --pattern` 刻意從開始等待時的紀錄位移量往後找，**不會**回頭搜尋先前的輸出。
這個範例會延後印出就緒訊息，讓你有時間先開始等待。

```bash
pairmux --json new --name web
pairmux --json run web 'sleep 5; printf "listening on %s\n" "127.0.0.1:3000"; while :; do sleep 60; done' --timeout 1s
pairmux --json wait web --pattern "listening on 127" --timeout 10s
```

```json
{"schema":"pairmux.v1","ok":true,"status":"pattern-found","terminal":"web","mode":"hooks","output":"listening on 127.0.0.1:3000","next":["pairmux peek web"]}
```

換成實際服務時，請先檢查 `run` 的回應，並搜尋已有的紀錄。

```bash
pairmux --json log web --grep "listening on 127"
```

範例刻意讓 shell 回顯的指令列不包含完整的就緒字串。否則服務還沒真的印出就緒訊息，
搜尋紀錄時就可能先比對到指令本身。

如果紀錄裡沒找到，再用 `wait --pattern` 等下一次出現。讀完紀錄到開始等待之間，
那一行也可能剛好出現。要完全消除這段空檔，請加上 `--done --cmd ID`，`ID` 是 `run` 回覆裡的 `cmd_id`
（v1.20.0 起）。這樣會搜尋那個指令印過的所有內容，包括開始等待之前的。

`--pattern` 用 RE2 正規表示式比對整理過的輸出（已移除 ANSI 控制碼），例如
`error|panic|listening` 能比對其中任一字串。練習完記得清掉持續執行的範例。

```bash
pairmux --json kill web
```

## 跑好幾個小時的工作 {#jobs-that-run-for-hours}

訓練模型或產生資料時，你只需要知道一件事：有沒有發生該處理的狀況？把所有條件放進同一個 `wait`，
最先成立的那一個就會結束等待：

```bash
pairmux --json new --name train
pairmux --json run train "python train.py" --timeout 30s
pairmux --json wait train --done --cmd 1 --pattern 'Traceback|out of memory|loss=nan' --stable 600000 --timeout 12h
```

`1` 是 `run` 回覆裡的 `cmd_id`。`--cmd` 要搭配 `--pattern` 或 `--stable` 使用，需要 v1.20.0。

| `status` | 發生了什麼 | 該做什麼 |
| --- | --- | --- |
| `done` | 指令結束了。 | 看 `exit_code`；`output` 是最後 20 行。 |
| `pattern-found` | 有一行符合字樣，指令可能還在跑。 | 讀 `output`，再決定要不要停掉。 |
| `stable` | 畫面已經 10 分鐘（`600000` 毫秒）沒有變化。 | 工作可能卡住了：`pairmux peek train`。 |
| `dead` | 終端機已經不在了。 | `pairmux log train --grep 'Traceback'` 仍然讀得到歷史輸出。 |
| `timeout` | 12 小時內什麼都沒發生。 | 用 `next` 裡的指令再等一次。 |

`--stable` 的時間要比這份工作正常情況下最安靜的一段還長，例如不印任何東西的評估階段。會動的進度條
或時鐘都算有變化。

加上 `--cmd` 後，`--pattern` 也會看開始等待之前印出的內容，所以沒有人在等的期間也不會漏掉。
如果某次符合的內容你看過後決定不處理，就用 `next` 裡的指令繼續等；其中的 `--after` 會略過已經看過的部分。

工作屬於終端機，不屬於啟動它的 agent。agent 重新啟動時工作會繼續跑，之後任何一個 session 都能接著等。
但重新開機後工作不會留下來，所以程式要自己存 checkpoint。

重複改寫同一行的進度條不會拖慢 pairmux：記憶體用量不會隨著日誌變大。日誌檔本身會佔用磁碟空間，
程式印多少就存多少，終端機保留多久就存多久。

## 從大量紀錄中找出一行 {#finding-one-line-in-a-huge-log}

輸出被截短時，回應會告訴你怎麼取得剩餘內容，不必重跑指令。

```json
"truncated":{"omitted_lines":1187,"get_full":"pairmux log build --cmd 17"}
```

接著直接查詢指定範圍內的完整紀錄。

```bash
pairmux --json log build --cmd 17            # 該指令的完整輸出
pairmux --json log build --grep "error|FAIL" # 所有符合的內容，附紀錄行號
pairmux --json log build --range 400:460     # 指定行號範圍
pairmux --json log build --range 1:end       # 整理後的所有紀錄行
```

平常查看輸出時有讀取上限，避免大量紀錄淹沒 agent。`peek` 最多讀取最後 64 KiB，
`log` 預設最多讀取最後 4 MiB，再保留 500 行。若略過了開頭的原始資料，回應會在
`truncated.omitted_bytes` 標出省略的位元組數，並提示可執行 `pairmux log NAME --range 1:end`
取回完整內容。明確指定 `--cmd`、`--grep` 或 `--range` 時會讀取所選範圍的全部紀錄，
回應可能很大。

## 實用提醒 {#tips}

- **先讀紀錄，別急著重跑。** 終端機紀錄裡已經有擷取到的指令輸出。重跑既費時，也可能改變狀態。
- **調整 `run` 的 `--head`／`--tail`**，決定回應裡直接顯示幾行輸出（預設為開頭 50 行、結尾 200 行）。
- **一個終端機一次跑一個指令。** 前一個指令還在執行時再跑第二個會收到 `E_BUSY`。若要平行處理，請用 `pairmux new` 另開終端機。
