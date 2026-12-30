---
title: 多個 agent 共用終端機
description: "讓多個 agent 共用 pairmux 終端機。了解 peek、log 和 wait 如何免鎖讀取、run 如何鎖定個別終端機，以及收到 E_BUSY envelope 時該怎麼分工。"
---

# 多個 agent 共用終端機

讀取終端機紀錄不用上鎖，**所以不論有多少個 agent，都能從同一個終端機取得資訊**。
每個終端機各有一把寫入鎖，確保同時呼叫的 `run` 會依序執行。`send`、`note` 和人類透過
`attach` 鍵入的內容都刻意略過這把鎖，需要另外協調。

## 讀取不用上鎖 {#reads-are-lock-free}

`peek`、`log`、`ls` 和 `wait` 都不會取得寫入鎖，也不會寫入紀錄事件。
同一個終端機可以讓任意數量的 agent 同時執行這些指令。

先由 agent A 建立共用的終端機。

```bash
pairmux --json new --name dev
```

`wait --pattern` 只會看到開始等待之後才寫入的輸出，因此 agent B 要趕在就緒訊息
可能出現之前開始等待。

```bash
# Agent B：這次呼叫會阻塞，agent A 仍可獨立工作。
pairmux --json wait dev --pattern "compiled successfully" --timeout 30s
```

B 等待時，agent A 啟動一個可以重現、會持續執行的範例。

```bash
pairmux --json run dev 'sleep 2; printf "compiled %s\n" successfully; while :; do sleep 60; done' --timeout 500ms
```

程式會輸出 `compiled successfully`，但回顯的指令列裡沒有這段完整字串，
因此等待中的 agent 不會誤以為服務已經就緒。

agent C 可以讀取同一份紀錄，不必和前兩個呼叫爭用鎖。

```bash
pairmux --json log dev --grep "error|warn"
pairmux --json peek dev
```

如果開始觀察時行程已經在跑，請先用 `log --grep` 搜尋歷史紀錄，再開始等待之後才會出現的字串。
要補上讀取紀錄到開始等待之間的短暫空檔，可以在觸發輸出前就從另一邊開始等，
也可以在等待逾時後再查一次紀錄。

## `run` 會鎖定個別終端機 {#run-takes-a-per-terminal-lock}

`run` 會透過 `flock` 取得該終端機的寫入鎖。持有鎖期間，如果另一個 agent 同時執行
`pairmux --json run dev "echo second"`，pairmux 會**立即**回傳 `E_BUSY` envelope，
列出持有鎖的行程 pid，不會排隊等候。

```json
{"schema":"pairmux.v1","ok":false,"status":"error","next":["pairmux peek dev"],"error":{"code":"E_BUSY","message":"another writer holds the lock: journal: write.lock held by pid 22018: journal: write lock held by another process","hint":"pairmux peek dev"}}
```

前一個指令還在執行時，若試著用 `run` 執行第二個指令，也會收到類似的 `E_BUSY`。

```text
error  E_BUSY
command 1 is still running: sleep 60
next:
  pairmux wait dev --done --cmd 1
  pairmux peek dev
```

呼叫會直接回傳，因此呼叫端應該用 `pairmux wait NAME` 或 `peek` 查看目前的工作，
等回傳狀態允許後才重試。別靠睡一段時間猜進度。這時仍然可以用 `peek`／`log` 讀取，
或改用別的終端機。`ls` 會在 `CMD` 欄直接顯示持有鎖的行程。

`send` 刻意不取得寫入鎖，因為它的用途就是回答 `run` 啟動後仍在等待輸入的互動式程式。
每個回答只送一次，接著用 `wait` 和 `peek` 確認，別重複輸入。`note` 也會略過寫入鎖，
透過另一個管道附加留言事件。這兩個指令都不表示第二個 agent 可以任意干預終端機的輸入。

```text
ok
  NAME  STATUS   MODE   CMD
  dev   running  hooks  sleep 8  [lock:22018]  (2026-07-20T09:14:03Z)
```

## 分工範例 {#a-division-of-labor-recipe}

每個會執行指令的角色各開一個終端機，只負責觀察的角色不需要自己的終端機。

```bash
# Agent A
pairmux --json new --name api

# Agent B
pairmux --json new --name tests
```

agent C 先在 `api` 等待就緒訊息，接著 agent A 從另一邊啟動服務。

```bash
# Agent C（先執行這個）
pairmux --json wait api --pattern "service-ready-42" --timeout 30s
```

```bash
# Agent A，趁 C 還在等待時執行
pairmux --json run api 'sleep 2; printf "service-ready-%s\n" "$((40+2))"; while :; do sleep 60; done' --timeout 500ms
```

agent B 可以獨立工作，完全不碰 `api`。

```bash
pairmux --json run tests 'printf "tests passed\n"'
```

## 實用原則 {#rules-of-thumb}

- **各自用不同的終端機執行指令。** 寫入鎖只協調 `run`，無法涵蓋所有終端機輸入。
- **把 `E_BUSY` 當成正常情況。** 這是正常回應，程式並沒有當機。先看誰持有鎖，再決定要等待或只讀取。
- **觀察時避免爭用寫入鎖。** 優先用 `peek`／`log`／`wait`。這些操作不會取得寫入鎖，也不會新增紀錄事件。
- **另外協調 `send`、`note` 和人類的操作。** 這些都會略過寫入鎖。人類交還控制權時用 `note` 留言，留言會寫進紀錄，attach 本身不會產生事件。請看[與人類協作](./human-collaboration.md)。

練習完記得清掉持續執行的範例終端機，之後仍能查閱紀錄。

```bash
pairmux --json kill api
pairmux --json kill dev
pairmux --json kill tests
```
