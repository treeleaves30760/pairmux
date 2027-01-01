# pairmux-terrarium

[English](README.md) | 繁體中文

這是 [KohakuTerrarium](https://github.com/Kohaku-Lab/KohakuTerrarium)（KT）的套件，用來執行要跑好幾個小時的
工作，例如訓練模型或產生資料。creature 在 [pairmux](https://github.com/treeleaves30760/pairmux) 終端機裡啟動
工作後就結束這一回合，工作執行期間不花任何 token。當指令結束、印出你指定的字樣，或畫面停住不動時，
會有一則訊息叫醒它。

需要 KohakuTerrarium 3.0.7 與 pairmux 1.20.0，或更新的版本。

```bash
git clone --depth 1 https://github.com/treeleaves30760/pairmux
kt install ./pairmux/integrations/kohakuterrarium
kt ui @pairmux-terrarium/creatures/long-jobs
```

| 內容 | 用途 |
| --- | --- |
| `pairmux_watch`（工具） | 叫醒 creature 一次。設定存在 session 裡，所以 KT 關閉、被強制結束或更新之後，仍會補報這段期間發生的事。 |
| `pairmux_keep`（plugin） | 讓工作在 KT 結束後繼續跑。沒有它，KT 會把工作連同 MCP 伺服器一起結束。 |
| `long-jobs`（creature） | 已設定好以上兩項的小型 creature。 |

如何加到你自己的 creature，請看[使用指南](https://pairmux-docs.treeleaves30760.com/zh-TW/guides/kohakuterrarium)。

## 測試

```bash
uv venv && uv pip install kohakuterrarium pytest
PAIRMUX_BIN=/path/to/pairmux .venv/bin/python -m pytest tests
```

測試會執行真正的 KohakuTerrarium 和真正的 pairmux，使用獨立的端點與資料夾，只有模型是照劇本回答的。
