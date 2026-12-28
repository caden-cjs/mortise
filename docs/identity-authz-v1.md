# 身份与授权提供方 v1（提案）

本文是 Mortise 侧的版本化线协议提案，不代表已实现或必须采用的运行能力。它只冻结可选提供方与项目适配器之间的格式及失败语义；不会建立运行时授权服务、身份库、策略库、管理 API 或迁移。当前没有项目必须接入。

## 所有权与采用路径

项目和业务服务继续拥有主体到本地用户/租户的映射、资源命名、ACL、策略、撤权和审计。默认路径是项目先使用自己的本地或项目所有 authority；项目可以把自己的授权接入 Mortise CLI/MCP 入口所调用的业务服务。Mortise 不要求每个项目把 ACL 交给 Mortise，也不把能力清单或客户端身份当作业务授权。

将来，项目可选地通过适配器接入实现本提案的 Mortise authority provider。提供方只回答它明确声明有权回答的身份映射或授权查询；项目仍可保留本地映射和策略。统一的基础身份管理只是未来可选路径，不是当前目标或隐含默认值。适配器不得把原始业务凭据转发到另一个 origin；只有另一个版本明确规定凭据转发、接收方和信任边界后，才可考虑此行为。

## 固定协议

- 版本标识为 `mortise.identity-authz/1`，通过每个 JSON 消息的 `contract` 字段精确协商。未知版本、字段或枚举不得被静默降级或忽略。
- 编码为 UTF-8 JSON；请求和响应使用 `application/json`。提供方基址由受信的部署配置确定，调用方不得从请求参数指定 origin。
- 每次调用提供方都必须使用专用业务/服务凭据，在线格式为 `Authorization: Bearer <opaque-credential>`。凭据必须专用于调用方和本协议用途，不得复用终端用户业务 bearer。凭据的发行、保存和吊销由其发行方负责。验证成功后仍须绑定下列 audience 与 caller；仅有有效 bearer 不是授权。v1 不要求没有采用 provider 的项目发行此凭据。
- 除 `Authorization` 外，必需的请求头为 `X-Mortise-Audience`、`X-Mortise-Caller`、`X-Mortise-Credential-Key`。audience 是目标服务或部署的稳定标识；caller 是被登记的 Mortise 实例/服务标识；credential-key 是凭据发行方定义的非秘密轮换代号。JSON body 中的 audience/caller 必须与请求头逐字节一致；响应必须原样回显这两个绑定值，调用方也必须核验。提供方必须验证 credential 对应的 audience、caller 和 key，不接受调用方自报字段与凭据不一致。
- 传输只允许受控私有网络上的 HTTP。此提案明确接受该网络上的被动拦截及主动篡改风险；不得将 HTTP 端点暴露到公网上，也不得把此例外解释为 HTTP 提供了机密性、完整性或认证。业务服务仍必须自行执行认证与授权，不得因接入提供方而取消自己的保护。
- 请求不得重定向；重定向不是换 origin 的授权委托。跨 origin 的业务凭据转发不属于 v1。

### 可选能力 A：身份映射查询

请求：`POST /identity-authz/v1/identity:resolve`

```json
{
  "contract": "mortise.identity-authz/1",
  "audience": "urn:example:media-prod",
  "caller": "urn:example:mortise-prod-1",
  "subject": "issuer-a:subject-42",
  "tenantHint": "tenant-red"
}
```

`subject` 是上游发行方限定的稳定不透明标识，不得使用邮箱等可变展示字段作为主体键。`tenantHint` 可省略；它只是项目提供的映射上下文，不授予 tenant 成员资格。成功响应：

```json
{
  "contract": "mortise.identity-authz/1",
  "audience": "urn:example:media-prod",
  "caller": "urn:example:mortise-prod-1",
  "status": "mapped",
  "subject": "issuer-a:subject-42",
  "tenant": "tenant-red",
  "authority": "project-media",
  "authorityRevision": "rev-17",
  "evaluatedAt": "2026-12-28T08:00:00Z",
  "validUntil": "2026-12-28T08:00:05Z"
}
```

此能力只提供身份映射，不表示任何资源操作已获准。`authorityRevision` 与时间字段必须由声称拥有映射权威的提供方给出；`validUntil` 必须是短期边界，且撤权后不得继续返回旧映射为有效。映射缺失使用 `status: "unmapped"`，不是空主体或默认租户。

### 可选能力 B：`show.read` 决策

请求：`POST /identity-authz/v1/decisions:check`

```json
{
  "contract": "mortise.identity-authz/1",
  "audience": "urn:example:media-prod",
  "caller": "urn:example:mortise-prod-1",
  "subject": "issuer-a:subject-42",
  "tenant": "tenant-red",
  "action": "show.read",
  "resource": {"type": "show", "id": "demo"}
}
```

请求中的 tenant 必须等于已验证映射结果中的 tenant；实现者必须在查询和资源读取两侧都隔离租户，不能以 `tenantHint`、资源 ID 或客户端过滤代替校验。v1 固定动作名为 `show.read`，由项目决定此动作对应的本地业务规则。授权查询和资源读取之间仍有竞态；业务服务必须按其自身事务/ACL 能力在实际读取时复核，Mortise 侧提案不定义事务或锁。

响应决策形状：

```json
{
  "contract": "mortise.identity-authz/1",
  "audience": "urn:example:media-prod",
  "caller": "urn:example:mortise-prod-1",
  "decision": "allow",
  "subject": "issuer-a:subject-42",
  "tenant": "tenant-red",
  "action": "show.read",
  "resource": {"type": "show", "id": "demo"},
  "policyRevision": "policy-31",
  "evaluatedAt": "2026-12-28T08:00:00Z",
  "validUntil": "2026-12-28T08:00:05Z"
}
```

`decision` 只可为 `allow` 或 `deny`。拒绝必须显式返回 `deny`；无此能力、未知策略或不确定结果都不得伪装成 allow。v1 不缓存 allow：每次受保护的业务读取都必须重新查询/复核，不得依赖历史 allow 或 `validUntil` 延长授权。声称拥有策略权威的提供方必须实时观察撤权，给出 `policyRevision` 及 `evaluatedAt`；`validUntil` 只用于发现过期响应，不授权缓存或离线继续放行。不同调用方、audience、tenant、subject、action、resource 的决定不得互相复用。

## HTTP 与错误语义

| HTTP | 稳定含义 | 调用方动作 |
| --- | --- | --- |
| `200` | 格式有效的 `mapped` / `unmapped` 或 `allow` / `deny` 业务响应 | 仅 `mapped` 或 `allow` 给出正向结果；deny/unmapped 按拒绝处理 |
| `401` | 凭据缺失、无效、过期或不适用于该协议 | 失败关闭；不重试其他凭据，不触达业务资源 |
| `403` | 已认证的调用方与 audience/caller/key 绑定错误，或请求的 tenant 与已验证映射不一致 | 失败关闭；不得把拒绝改写为未授权身份后再查询 |
| `503` | 提供方不可用、超时、响应过期/不完整、版本或格式不支持，或 authority 状态不确定 | 失败关闭；不缓存既有 allow，不降级到允许 |

身份映射的 `unmapped` 和授权 `deny` 是正常的 `200` 业务拒绝，不与认证失败混淆。调用方绑定错误或请求 tenant 与映射不一致按 `403` 处理。响应的 audience/caller 与请求不一致、损坏 JSON、未知版本、缺少权威新鲜度字段或已过期结果按 `503` 处理；请求不可达而无法确认提供方结果也按 `503`。没有“临时允许”或 fail-open 路径。

## 审计、隐私与轮换

执行方按项目职责记录最小事件：时间、协议版本、caller、audience、credential-key、authority/策略版本（若可用）、动作、资源类型、资源的项目级非敏感标识、结果/稳定失败类别及可关联请求 ID。subject 和 tenant 仅在业务审计确需关联时记录；宜使用项目定义的不可逆/受控标识。禁止记录 bearer、完整请求头、密钥材料、原始映射令牌、敏感响应正文或未脱敏上游错误。

轮换通过发行多个短期 credential-key 并在有界窗口内重叠接受完成；撤销旧 key 后必须拒绝它。提供方须声明其 key/revocation 可见性；若不能确认当前撤权状态，则返回 `503`，不延用旧 allow。具体存储、分发、重叠时长和项目用户会话撤销由凭据发行方/项目决定，v1 不建立统一存储或管理面。

## 兼容与验收边界

v1 只定义上述两个可选查询能力及其 JSON 形状。部署配置必须显式声明提供方启用的能力；v1 没有能力发现端点。能力缺失必须被显式识别，不得猜测端点、扩展动作或默认租户。新增字段或改变既有字段语义需发布新协议版本；v1 接收方拒绝未知字段。项目可不采用 v1，或先仅在自己的 authority 与服务之间使用等价本地映射/ACL。未来 Mortise authority 只能通过明确适配器/provider 边界提供可选能力，不改变 CLI/MCP 现有服务契约。

本仓的确定性夹具见 [`tests/fixtures/identity-authz-v1.json`](../tests/fixtures/identity-authz-v1.json)，形状检查见 [`tests/test_identity_authz_contract.py`](../tests/test_identity_authz_contract.py)。它们只验证 v1 JSON 线格式与拒绝反例，不实现网络客户端、凭据验证、租户策略、撤权系统或事务一致性，也不证明任何生产服务符合此提案。
