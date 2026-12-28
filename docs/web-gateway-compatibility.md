# Web 网关兼容性与安全边界

本文区分当前实现事实与未来建议目标。目标是让应用团队能够独立决定业务服务生命周期，并且不把节点发现控制台误认为业务 API 网关。本文件不宣称新增任何代理、浏览器鉴权或跨域能力。

## 当前实现事实

- 当前没有通用业务 HTTP 网关、反向代理或跨节点业务路由。CLI/MCP 只调用受信清单中登记的固定只读能力；其合同见[能力入口 L2](capability-runtime.md)，服务提供方责任见[服务开发指南](service-development.md)。
- `mortise discover --web` 只服务于节点发现状态与拓扑快照。它不代理 `capability.Node.Call`、不读取能力清单、不读取 `MORTISE_TOKEN`，也不构成业务授权源。网络 PSK 只用于发现网络成员接入，边界见[发现合同](discovery-runtime.md#目标与边界)。
- 现有嵌入式 UI 使用绝对 `/api/v1/snapshot` 请求；静态根只允许 `/` 和 `/assets/`。服务端按实际监听地址严格检查 Host，并拒绝不匹配的非空 Origin。没有配置代理根路径或 `X-Forwarded-*` 信任策略。
- 当前控制台由 `http.Server` 提供明文 HTTP。尽管可绑定回环或受限 RFC1918 地址，不能据此宣称支持 TLS、反向代理终止 TLS、代理 path prefix 或跨域访问。代理改写 Host/Origin 还可能直接触发现有拒绝逻辑。
- 发现控制台没有业务 API，也没有浏览器端 Mortise 凭据。跨域身份、用户委托、跨节点访问和代理授权都属于尚未设计/批准的安全问题，不应被视为已支持。

上述事实对应 `internal/webconsole/server.go`、`internal/webconsole/assets/console.js` 与 `cmd/mortise/discover.go` 当前工作树实现。它们是本工作树观察，不表示这些未提交文件已进入 HEAD、发布或远端验收。

## 未来兼容要求（建议目标，尚未实现）

未来若另行批准并实现 Web 业务入口，必须先新增独立合同与威胁模型，不能借用 `discover --web` 来隐式扩展业务权限。默认优先同源部署；一个受信 Web 应用只应向固定、显式登记的后端能力发请求。

### URL 与路由

- UI 构建应支持相对 base URL 与可配置 path prefix，不能硬编码域名或根路径。反代前缀剥离/保留规则必须显式配置，并由部署健康检查确认最终 base URL。
- API 路由与 SPA 静态路由分区。未知 API 路径返回明确 404/405 和 JSON 错误，绝不回退成 `index.html`；静态资源/页面路由刷新也必须在授权范围内得到预期内容。
- UI 只能访问固定后端 origin 与固定能力路径。禁止把用户输入拼入上游主机、scheme 或任意完整 URL；禁止开放 arbitrary-origin 代理或通用 URL fetch。

### 代理与浏览器信任边界

- 若部署使用反向代理，应只信任部署明确列出的代理来源，并在边界校验/重写 Host、`Forwarded`、`X-Forwarded-Host`、`X-Forwarded-Proto` 与 path prefix；外部客户端提供的转发头不得直接决定 origin、安全 URL 或授权。
- TLS 必须端到端，或在明确列出的可信代理处终止且代理到应用的链路仍具备受控保护。应用不得仅因 `X-Forwarded-Proto: https` 就相信连接安全；部署检查须覆盖明文旁路端口与证书/代理配置。
- Origin/CORS 默认关闭。若经安全评审为特定同源部署开放例外，必须精确 allowlist scheme/host/port，不允许 `*`、反射任意 Origin 或配合凭据通配；非浏览器调用也不能绕过对象级授权。
- 浏览器绝不持有 `MORTISE_TOKEN`、网络 PSK、管理员 Bearer 或等价长效秘密。不得透传用户 cookie、Authorization、客户端证书身份或其他会话凭据到任意/未绑定 origin；不得通过 URL、日志、错误文本或静态资源泄露令牌。
- 任何代理凭据都只能由服务端保管，并按目标服务、主体委托、对象和操作执行授权。当前没有用户委托模型；在模型、审计、撤销和滥用防护批准前，不支持跨域或用户委托访问。

### 状态与失败行为

- 页面深链和刷新必须正确恢复；静态 fallback 只适用于明确允许的 UI 路由，API 永不 fallback。
- 浏览器请求需有界超时；同一快照/资源的轮询应单飞，前一请求未完成时不能无限叠加请求。超时、断网或服务端错误时保留最后一次有效数据并明确标为陈旧/读取失败，不得渲染成空状态或离线事实。
- 重连应退避并限制并发。恢复连接后用完整快照重新同步，再清除陈旧标记；不得把迟到的旧响应覆盖较新的连接状态。
- API/schema 与静态 UI 资源必须发布为可识别版本。更新和回退要作为同一组兼容版本部署；失败时恢复上一组 UI、代理配置和后端合同，并验证健康状态。未知结果要先核实部署状态，不得盲目重复有副作用的发布动作。

## 验收矩阵

本表区分仓库已有测试覆盖与未来测试要求。测试代码存在不等于本次运行通过；本次命令的退出状态应在交付说明中另行报告。`future` 项在实现之前均不得描述成已支持或已通过。

| 范围 | 现有实现/测试证据 | 未来验收要求 | 状态 |
| --- | --- | --- | --- |
| 业务调用入口 | `tests/test_entries.py`、`tests/test_service_contract.py` 以真实 CLI/MCP、隔离回环服务核对固定能力调用、鉴权撤销与两入口结果 | 不变更既有 L2 合同；业务对象授权、审计需由应用自己的集成测试覆盖 | implemented coverage |
| 发现台 Host/Origin、只读与安全响应 | `internal/webconsole/server_test.go` 覆盖外部 Host/Origin、方法、安全头和字段白名单 | 代理链路须补可信转发头与伪造头反例 | implemented coverage / future proxy test |
| 当前根路径和 API | `server.go` 固定 `/`、`/assets/`、`/api/v1/snapshot`；UI fetch 使用绝对 `/api/v1/snapshot` | path prefix、base URL、API 不落入 SPA fallback 和页面刷新测试 | 当前非兼容 / future test |
| 业务网关、TLS、浏览器凭据 | 当前没有通用代理；控制台为明文 HTTP，不持有业务 Bearer | 同源代理、TLS 信任边界、Host/Forwarded 校验、无秘密泄漏及禁止任意 origin 的浏览器/端到端测试 | 未实现 / future test |
| 轮询与重连 | 当前 UI 轮询发现快照，失败时保留最后画面并标记读取失败 | 有界超时、单飞轮询、陈旧标记、迟到响应排序、退避重连与恢复完整同步测试 | partial current / future test |
| 整组版本回滚 | 目前无业务网关版本管理 | UI、代理配置、API 合同原子兼容发布与上一组回滚演练 | future test |

当前发现服务/控制台的完整命令和实现验收边界以[发现合同](discovery-runtime.md#验收)为准；本表不替代其命令，也不声称当前工作树之外的 CI、真实组播或浏览器验收已通过。

## 变更门槛

任何通用网关、用户委托、跨域或 TLS 反代实现，都必须先明确数据流、身份来源、授权主体、密钥存储、审计/撤销、跨站请求防护与回退方案，并为每项边界增加失败反例和浏览器/部署端到端证据。若设计依赖尚未批准的用户委托或跨域授权，保持未实现状态并先修订本合同，不得通过放宽当前发现台的 Host/Origin 检查来“兼容”。
