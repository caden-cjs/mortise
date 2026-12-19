# Mortise 研发入口

## 规范与责任

- 本仓采用榫尺（Tenon Spec），来源和固定提交见 [tenon-spec.json](tenon-spec.json)。不复制上游规范，不依赖上游的浮动分支。
- 本仓维护者负责规范采用、范围和升级决策。任何升级只改锁定版本并在 PR 中说明影响及验证结果。

## 本仓边界

- 本仓负责运行底座；跨项目研发规范由榫尺仓维护。
- 只读能力、CLI/MCP 入口与权限边界由[能力入口子系统合同](docs/capability-runtime.md)维护。

## 验证

规范锁定见[接入与验证](docs/tenon-adoption.md)；运行改动按[能力入口验收](docs/capability-runtime.md#可复验边界)执行 Go 测试及真实 CLI/MCP 客户端测试。没有自动合并门禁，不能把离线检查当作合并授权。
