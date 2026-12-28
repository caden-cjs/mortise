# 能力入口 v0.1（L2 合同）

局域网节点发现由独立的[发现合同](discovery-runtime.md)管理；它不改变 CLI/MCP 能力入口、授权或 `capability.Node.Call` 语义。

服务提供方接入步骤、安全责任与 `media.ingest_status` 示例见[自研服务接口开发指南](service-development.md)；本合同继续唯一维护 Mortise 调用侧规则。

本合同 v0.1 的业务令牌接线和现有 CLI/MCP 行为不因[身份与授权提供方 v1 提案](identity-authz-v1.md)改变。该提案是可选、尚未实现的线格式；项目仍自行拥有身份映射、租户和 ACL，当前服务仍须逐请求执行自己的认证与授权。

## 一个业务实现，两种入口

应用负责一个有明确权限和结果语义的 HTTP 接口。节点所有者在受信清单里显式登记它及其属性；CLI 和 MCP 从同一清单生成描述，实际调用走同一个 `capability.Node.Call`。不扫描 OpenAPI，不代理任意 URL，不加载 shell 或第三方代码。该清单只包含本实例选择公布的能力；不要放密钥。节点无需连接中央注册表。

- 有源码：应用使用任何语言，在原进程增加或复用一个符合合同的 HTTP GET。Go 应用也可导入 `github.com/caden-cjs/mortise/capability`。
- 无源码：如果现有接口不符合回执或鉴权约定，可在同机配一个只读 HTTP 适配器，将原服务的权限和结果映射为该合同。**不是任意旧接口配个 URL 就自动安全可用。**
- 交付形态：原有 CLI/MCP 能力入口不依赖第三方 Go 库；Mortise 二进制额外携带供独立 `discover` 子命令使用的 libp2p 依赖。CLI 按次启动，MCP 由客户端作为 stdio 子进程启动，`discover` 独立长驻。HTTP 是业务接入接口，本版没有公共 HTTP 代理或跨节点注册中心。

## 清单与输入

[最小示例](../examples/catalog/mortise.json)。`version:1` 是清单格式；每个能力还需有独立的 `version`、稳定 `id`、用途、结果说明 `output`、目标服务应执行的权限 `permission`、`effect:read`、固定路由及入参。输出/权限描述供人和 Agent 发现，不代替服务端验证。ID 在本实例内唯一，两入口均使用原 ID，不靠别名猜测。命名从小写字母开始，支持点分段和下划线。

`properties` + `required` 声明对象参数的 v0.1 子集：字符串、64 位有符号整数、布尔值；拒绝多余字段、null 或不匹配类型。参数经统一校验后用 URL 编码的查询参数传递，**只用于非敏感查询条件**。暂不支持嵌套对象、上传或写操作。启动即拒绝非只读能力。不要将会产生业务写入的 GET 错标为只读。

`origin` 固定为同一受信后端；仅支持 HTTPS 或字面回环 IP 的 HTTP。禁止在路径插槽、查询参数等处注入目标主机。请求不跟随重定向；超时 5 秒；回执上限 1 MiB。每次调用携带启动者注入的 `MORTISE_TOKEN`，不是网关管理员代调用；发现不使用该令牌。**清单是部署配置，不应允许 Agent/未受信远端写入。** 原服务必须按当前主体、目标和操作实时鉴权和审计，返回 401 或 403，不能只依赖框架的只读描述。若同一实例有多类服务凭据，需另行设计；首版不共享用户令牌给多个 origin。

## 回执与错误

HTTP 200 还不是业务成功。服务应返回 JSON 对象：

| status | 必需 | 语义 |
| --- | --- | --- |
| succeeded | 非 null 的 data | 完成这次读取，不表示其他流程已成功 |
| pending | operationId | 后台仍在进行；应用应同时声明可查询该操作的只读能力 |
| failed | error.code/message/next | 确知失败，给出下一步 |
| unknown | error.code/message/next | 结果未核实，先查证，不能解释为空结果 |

`operationId` 可出现在其他状态。框架补齐 `instance` 和 `capability`；两种客户端得到相同业务载荷。底层连接失败、重定向、越权、坏 JSON 或缺失回执将报告为框架失败，不会冒充空数据或已完成。错误码包括 `UNAUTHORIZED`、`FORBIDDEN`、`INVALID_ARGUMENT`、`NOT_FOUND`、`UPSTREAM_UNAVAILABLE`、`UPSTREAM_ERROR`、`INVALID_RESPONSE` 和 `INVALID_RECEIPT`。上游原始错误页和 Bearer 不写入错误信息。业务服务仍须避免在正常返回字段和业务错误中回传密钥。

CLI 的 `list`、`describe ID`、`call ID [JSON]` 默认输出 JSON；成功/待处理退出 0，失败或未知退出 1，命令或配置有误退出 2，诊断在 stderr。Agent 应读取 `status`，不能仅看退出码。MCP 用 stdio、JSON-RPC 2.0 和 [MCP 2025-06-18](https://modelcontextprotocol.io/specification/2025-06-18/server/tools)，只提供初始化、ping 和工具列表/调用。`tools/list` 的 inputSchema 与 CLI 相同，能力版本、读写性质、输出说明、权限在 `_meta`。工具调用结果含同一份 `structuredContent` 与文本兼容副本；协议错误（例如点名一个不存在的工具）使用 JSON-RPC 错误。当前单会话依次处理调用，没有异步取消或热更新清单；改清单须重启 MCP，服务端撤权不必重启。

## 可复验边界

```sh
go test ./...
go vet ./...
go build -o ./mortise ./cmd/mortise
# 下列依赖只供测试环境；不会进入 Mortise 可执行文件。
python3 -m venv .venv
.venv/bin/python -m pip install -r tests/requirements.txt
MORTISE_BIN="$PWD/mortise" .venv/bin/python -B tests/test_entries.py -v
```

进程验收使用本地临时目录、唯一回环端口、虚构节目和测试令牌。官方 Python MCP 客户端握手并实际列出、调用工具，与外部 CLI 进程比较；直接未授权调用、参数错误不触达业务、发布第二条显式能力和已连接会话撤权均有断言。Go 用例覆盖清单拒绝、读结果不确定、重定向不发送第二次请求和读失败不报空成功。未实现真实身份系统、跨节点配对、统一审计库、写/审批/幂等或生产 FileHub 适配；单机旧清单撤权测试不等于真实跨节点验收。本合同不升级榫尺锁，不宣称开启 CI 门禁或完成生产验收。
