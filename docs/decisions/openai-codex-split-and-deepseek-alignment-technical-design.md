# OpenAI Codex 拆分、标准 Responses 回归与 DeepSeek 协议对齐技术方案

> 设计记录：记录本次在不引入第三方厂商 SDK 的前提下，拆分 `openai_codex` 与标准 `openai_responses`、增强 `openai_compatible` 及同步 DeepSeek 最新工具契约的理由与取舍。当前说明见[配置参考](../reference/configuration.md)与[CLI 参考](../reference/cli.md)。返回[设计记录导航](README.md)。

## 文档状态

- 状态：已实施（本地测试与静态检查完成；真实 OpenAI / DeepSeek 远端 live 调用未执行）。
- 基线与实施日期：2026-12-25。
- 替代关系：部分替代 [OpenAI Responses adapter → Alpha Search](openai-responses-alpha-search-technical-design.md)（原 `/v1/alpha/search` 实现迁至 `openai_codex`，`openai_responses` 回归标准 `/v1/responses`）；同步更新 [DeepSeek Search / Fetch provider](deepseek-search-fetch-provider-technical-design.md) 的上游字符上限与限速契约。

## 背景与关键决定

### 1. 继续使用轻量 `net/http`，不接入官方 SDK

- DeepSeek `/v1/tools/search` 与 `/v1/tools/fetch` 无官方 Go SDK；OpenAI Codex `/v1/alpha/search` 不在公开 OpenAPI 及 `openai-go` 类型化接口覆盖范围内；`openai_compatible` 面向异构兼容网关，需要灵活透传扩展字段与兜底解析 SSE。
- `onesearch` 统一由 `internal/providers/` 控制错误分类、响应体积上限、零隐式重试（交由上层跨 provider fallback）及敏感字段脱敏，维持 `go.mod` 轻依赖更利于多平台 CLI 分发。

### 2. 拆分 `openai_codex` 与标准 `openai_responses`

- 新增 `openai_codex` provider（adapter `openai_codex`，aliases `openai-codex`、`codex`、`alpha-search`、`openai-alpha-search`），承接原 [openai_alpha_search.go](../../internal/providers/openai_alpha_search.go) 的 `POST /v1/alpha/search` 实现；共用 `OPENAI_API_KEY`，默认 `enabled: false`，不写入 `defaultRuntimeRoutes()`，由 `routesWithProviderCapabilities()` 自动追加到 `answer_search` 末段。
- `openai_responses` 恢复对接 OpenAI 官方标准 `POST /v1/responses`（实现见 [openai_responses.go](../../internal/providers/openai_responses.go)），默认 `settings` 包含 `model: "gpt-4.1"`、`stream: false`、`tools: ["web_search"]`、`tool_choice: "required"` 与 `include: ["web_search_call.action.sources"]`（若第三方网关不识别 `include`，可在配置中设 `"include": false` 关闭）。
- 与 [xai.go](../../internal/providers/xai.go) 共用的 Responses 解析器补齐两项能力：按“内联 `url_citation` 优先、`web_search_call.action.sources` 补充”的顺序提取并去重来源；修复 SSE 流式解析在收集文本增量后丢弃 `response.completed` 来源的问题。
- `openai_responses`、`openai_codex`、`openai_compatible` 三者不互相隐式降级，失败交由外层 `answer_search` fallback 处理。

### 3. `openai_compatible` 向后兼容增强

- [openai.go](../../internal/providers/openai.go) 新增可选 `web_search_options` 透传，适配 OpenAI Chat Completions 搜索模型。
- `extractCitations()` 新增解析标准 `annotations` 中的 `url_citation`（兼容嵌套与扁平结构），同时保留原有 `citations` 字段提取；`parseChatSSE()` 同步收集流式分片中的引文并输出 `sources(...)`。

### 4. DeepSeek 坚持直连 `/v1/tools/*` 并同步最新上限

- `onesearch` 将候选发现（`source_search`）与单页取证（`page_fetch`）与模型作答（`answer_search`）分层。直连 `/v1/tools/search` 与 `/v1/tools/fetch` 输出确定、结构化、无模型改写延迟；若需使用 DeepSeek 对话服务端联网工具（`deepseek_web_search`），可直接通过 `openai_compatible` 或标准 `openai_responses` 配置复用，无需新增专属对话 adapter。
- 将 `DeepSeekMaxQueryRunes` 由 `128` 同步至官方最新上限 `10000`（[deepseek.go](../../internal/providers/deepseek.go)），同步更新 CLI manifest `deepseek.search` 的 `query` 描述、内置 Skill 与中英文参考文档（含 Search 100 QPS / Fetch 25 QPS 限速说明）。

## 验证与边界

```powershell
go test -count=1 ./...
go vet ./...
go run ./cmd/onesearch smoke --mock --format json
git diff --check
```

- 以上本地测试、静态检查、manifest golden diff 审查与文档路径卫生扫描均已通过。
- 本次未对真实 `api.openai.com` 或 `api.deepseek.com` 发起联网请求；真实账号权限、默认模型可用性与线上 `include` 兼容性属于未验证边界。
