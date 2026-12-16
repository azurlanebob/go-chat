# azurlanebob/go-chat

**Go WebSocket Gateway, Multi-NPC Scene Director & Chat Hot-Path Benchmark Service**

本倉庫為 **azurlanebob** 系統的即時通訊與多 NPC 導演引擎，同時實作與 `azurlanebob/laravel-api` 共用同一套 [OpenAPI 3.1 契約](https://github.com/azurlanebob/docs/blob/main/specs/openapi.yaml) 的 Go 版熱點訊息查詢 API。

## 核心能力

- **WebSocket 即時串流閘道 (`GET /ws/{roomId}`)**：
  - 無狀態水平擴充設計，跨 Pod 廣播透過 **Redis Sentinel Pub/Sub** 同步
  - 支援 `user.message` 與 `scene.update`（動態切換地點/天氣/氛圍）
  - 逐字串流事件協議：`scene.updated`、`message.stream.start`、`message.stream.delta`、`message.stream.end`
- **Multi-NPC Scene Director（多 NPC 導演與旁白引擎）**：
  - 自動調度場景旁白 (`narrator`) 與多名在場 NPC 依序接話（後續 NPC 會讀取前一位 NPC 的發言自然互動）
  - 內建 `MAX_TURNS_PER_ROUND` 成本護欄（預設上限 3 輪）
  - 支援串流呼叫 **Gemini API**（未注入 `GEMINI_API_KEY` 時自動降級為內建多 NPC 模擬串流器，便於離線測試）
- **雙引擎熱點對照 API (`GET /v1/rooms/{roomId}/messages`)**：
  - 與 `laravel-api` 100% 相同 OpenAPI 契約（`engine: "go"`）
  - 最新訊息優先讀取 **Redis Sentinel** 熱快取；歷史翻頁採 `(room_id, id)` 游標分頁查詢 **TiDB**（嚴禁 `OFFSET`）
- **結構化 JSON 日誌 & Container-First**：`log/slog` JSON 輸出供 New Relic 攝取；本機零安裝 Go，開發透過 Docker + `air` 熱重載。

## 端點一覽

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/healthz` | Liveness / Readiness 探針（`engine: "go"`） |
| `GET` | `/v1/rooms/{roomId}/messages` | 聊天室訊息游標分頁查詢（支援 `before_id`、`limit` 1..100） |
| `GET` | `/ws/{roomId}` | 多 NPC 動態場景即時 WebSocket 串流連線 |

## 容器化開發與測試

```bash
# 啟動 Go + Air 熱重載開發容器 (Port 8083)
docker compose up --build

# 在容器內執行含 Race Detector 的單元測試
docker compose run --rm go-chat go test -v -race -cover ./...
```
