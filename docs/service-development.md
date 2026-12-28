# 自研只读服务接口开发指南（L2 合同）

## 权威边界

本文是服务接入侧 L2 单一事实源，规定业务 HTTP 接口、回执、安全边界和验收。[能力入口合同](capability-runtime.md)唯一规定清单校验、CLI/MCP 表现及框架传输错误；[发现合同](discovery-runtime.md)唯一规定发现协议与网络 PSK。本文遵守 `tenon-spec.json` 锁定提交 `2f142e3c7aa05b4639ecba70a95240ab5f366b75` 的[研发规范](https://github.com/caden-cjs/tenon-spec/blob/2f142e3c7aa05b4639ecba70a95240ab5f366b75/docs/engineering.md)与[多层共识](https://github.com/caden-cjs/tenon-spec/blob/2f142e3c7aa05b4639ecba70a95240ab5f366b75/docs/consensus.md)：L2 不得放宽 L0/L1，每种行为只有一个权威说明，失败、未知和验收证据须区分。

## 接入步骤

1. 先按[能力入口合同的单一实现与双入口](capability-runtime.md#一个业务实现两种入口)、[清单与输入](capability-runtime.md#清单与输入)、[回执与错误](capability-runtime.md#回执与错误)了解调用侧唯一合同；发现 PSK 只按[发现合同的目标与边界](discovery-runtime.md#目标与边界)处理。这里不另立清单、状态、错误码或 CLI/MCP 规则。
2. 在原业务服务中增加固定路由、无副作用 GET，只接收非敏感查询条件并返回符合能力入口合同的回执。复用旧接口时由适配器映射原业务语义，不得把写操作伪装成 GET。
3. 将服务接口显式登记到受信清单，使用稳定能力 ID；节点所有者维护清单，不让 Agent/远端修改。用 CLI `list` / `describe` 检查声明，再用 `call` 或 MCP 调用实际入口。入口输出、参数约束和错误语义均以[能力入口合同](capability-runtime.md)为准。
4. 上线前按[能力入口合同的可复验边界](capability-runtime.md#可复验边界)执行 Go 检查和官方 MCP 客户端验收，并补齐本服务的失败反例、授权撤销和对象边界用例。夹具通过不代表生产身份、对象权限或审计已验证。

## 直接基于底座开发

Mortise 是已登记能力的调用运行底座，不是应用宿主或业务服务管理器。应用/服务继续持有自己的进程生命周期、数据库与业务状态、身份会话、对象 ACL、审计记录和发布节奏；CLI 与 MCP 是调用同一组固定能力合同的两种入口，不接管服务、不共享业务状态，也不因展示了能力描述而替代服务授权。HTTP 端点和能力 ID 应显式、稳定且用途单一；不要把任意 URL、动态路由或整套 OpenAPI 暴露为能力。

服务端必须对每次请求按当前主体、对象和操作实时鉴权，并记录足以追溯授权决策与结果的审计事件。不要只在启动时检查一次权限、依赖客户端过滤对象，或把“只读”描述当作对象 ACL。身份到 HTTP 调用方令牌的注入由部署/调用环境负责；浏览器不应接触该凭据。能力字段、凭据接线、路由限制与回执形状仍以[能力入口合同](capability-runtime.md)为准，本节不复制其字段清单和错误码。

[身份与授权提供方 v1](identity-authz-v1.md)仅为未来可选的 provider/adapter 线格式提案，不要求接入，也不转移项目的主体/租户映射、ACL、撤权或审计所有权；本文现有业务 Bearer 和逐请求服务端鉴权要求保持不变。

### 本地开发、启动与就绪

把业务应用作为独立进程开发和启动，使用隔离的本地数据库/测试数据及仅限本地的凭据。Mortise 的清单只登记该应用愿意提供的固定只读路由；`call` 或 MCP 调用的目标仍是应用，而不是 Mortise 代管的业务状态。调试示例可参照上面的 `media.ingest_status`，生产启动参数、身份映射、监听范围和秘密管理则由应用自己的部署合同定义。

应用应提供可由其部署平台检查的就绪信号：依赖尚未可用时不宣告 ready；就绪只表示可以接收请求，不代表调用者已获对象权限。启动期间尚未就绪时，服务应返回稳定的可恢复失败语义，不能返回空成功。收到 SIGINT/SIGTERM 后，先停止接收新请求，再在有界时间内完成/取消在途请求并关闭数据库、消息客户端等资源；不要把 Mortise CLI/MCP 进程退出误当成业务服务已经关闭。上述是接入方应落实的生命周期约定，当前 Mortise 不负责替应用实现健康探针或进程编排。

建议本地迭代按以下顺序操作，实际服务命令由应用仓库决定：

```text
1. 启动隔离依赖和业务服务，等待其 readiness 成功
2. 使用本地可信清单运行 mortise list / describe / call
3. 用同一清单与调用身份从 MCP stdio 入口执行同一能力
4. 停止 Mortise 客户端，再向业务服务发送 SIGTERM 并确认资源释放
```

### 失败处理、超时与版本回退

调用入口会把传输失败与业务回执分开；应用应返回可判定且不泄密的业务状态。收到失败或超时不等于请求一定没有到达服务端；本版能力限于无副作用读取，仍应先核对服务状态再重试。具体状态含义、传输超时和错误标识只看[能力入口合同的回执与错误](capability-runtime.md#回执与错误)，不要在应用文档中另造 Mortise 错误码。

能力的独立 `version` 用于标识应用提供的能力合同，不是 Mortise 自动协商或自动回退机制。兼容变更应保留已有 ID/语义并按应用自身的发布策略滚动；不兼容的参数或结果变更先协调消费者，再切换清单和服务版本。若新版本出现错误或 `unknown`，先按服务审计/业务记录确认请求结果，再将应用与清单作为同一组回到上一已验证组合，并通过 CLI 与 MCP 重验；不得仅回滚清单却保留不兼容服务，也不得把 `pending`、超时或未知结果当成成功。

业务权限和结果由服务端负责；本服务应覆盖其对象边界用例（参见下方验收范围）。实时鉴权与审计要求以[能力入口合同：清单与输入](capability-runtime.md#清单与输入)为准。错误和日志不可泄露业务 Bearer、发现 PSK 或敏感上游响应。

业务 Bearer 与 origin 规则见[能力入口合同：清单与输入](capability-runtime.md#清单与输入)；发现 PSK 规则见[发现合同：目标与边界](discovery-runtime.md#目标与边界)。控制台的只读展示不代表业务授权，不应代服务端执行调用或转发管理员凭据。

超时、回执、HTTP 错误映射、重试、参数限制、origin/path 与 CLI/MCP 差异均由链接的能力入口 L2 合同唯一维护。服务实现须提供可核实业务状态，不得把未知写成空成功；传输成功也不代表业务成功。

## `media.ingest_status` 示例

[清单](../examples/catalog/mortise.json)声明 `media.ingest_status`，由固定 `/media/status` 查询 `show` 并返回虚构数据。[Python 夹具](../examples/catalog/service.py)从临时文件读取共享演示令牌，仅验证 Bearer 接线和示例结果；没有真实用户身份、对象 ACL、细粒度实时授权/审计或媒体目录，不能作为生产服务。

手动运行须让清单 origin 与隔离回环服务端口相同：

```sh
go build -o /tmp/mortise ./cmd/mortise
tokenfile="$(mktemp)"
printf '%s' 'fixture-reader-only' > "$tokenfile"
python3 examples/catalog/service.py --token-file "$tokenfile" --port 18791
```

另一终端：

```sh
export MORTISE_TOKEN=fixture-reader-only
/tmp/mortise -config examples/catalog/mortise.json list
/tmp/mortise -config examples/catalog/mortise.json describe media.ingest_status
/tmp/mortise -config examples/catalog/mortise.json call media.ingest_status '{"show":"demo"}'
```

预期 `succeeded` 且 `data.verifiedEpisodes: 10`。同一二进制和清单启动 MCP stdio 后调用相同 ID/参数，`structuredContent` 应与 CLI 相同；MCP 协议细节见[能力入口合同](capability-runtime.md)。手动静态端口须与清单 origin 同步；自动测试使用动态隔离端口，不连接生产目标。

## 验收、迁移与回滚

`tests/test_entries.py` 和 `tests/test_service_contract.py` 通过真实 CLI/MCP、官方 Python MCP 客户端、临时清单/token 与隔离回环端口验证示例成功结果、入口一致性、坏参零触达、缺业务令牌和服务端撤权对现有 MCP 会话即时生效。这只证明入口与夹具，不证明生产身份、对象 ACL 或审计；通用契约和其他边界以[能力入口合同的可复验边界](capability-runtime.md#可复验边界)为准。

新服务宜在原应用增加无副作用 GET，使用新稳定能力 ID；不得暗改既有接口含义、输入或结果。旧接口可由同机只读适配器映射，但须沿用[能力入口合同的授权和回执规则](capability-runtime.md#一个业务实现两种入口)，不能认为“加 URL”就是安全接入。改变输入/结果语义前评估消费者并安排兼容窗口；Mortise 不协商能力版本，清单变更需重启入口进程。回滚恢复上一组已验证服务与清单后，用 CLI/MCP 重验。删清单不等于撤销服务授权；紧急撤权由服务端执行并核实拒绝结果。

未实现能力及其当前边界以[能力入口合同](capability-runtime.md)为准；引入新行为前先修订所属 L2 合同和代码，再加失败反例与入口验收。
