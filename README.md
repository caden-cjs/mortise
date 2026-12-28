# Mortise · 卯座

应用提供一个受授权的业务接口，卯座按显式清单自动提供 CLI 和 MCP 两种用法，不必分别实现。首版可运行范围是**单节点的只读查询**，没有中心注册表，也不会自动暴露应用所有路由。

## 五分钟验证

需要 Go 1.22+；示例的 Python 3 只用来扮演一个独立 HTTP 应用，不是卯座运行依赖。在仓库根目录执行：

```sh
go build -o ./mortise ./cmd/mortise
# 终端 A，准备仅限这次演示的临时令牌文件
tokenfile="$(mktemp)"
printf '%s' 'local-fixture-only' > "$tokenfile"
python3 examples/catalog/service.py --token-file "$tokenfile"
```

```sh
# 终端 B
export MORTISE_TOKEN=local-fixture-only
./mortise -config examples/catalog/mortise.json list
./mortise -config examples/catalog/mortise.json describe media.ingest_status
./mortise -config examples/catalog/mortise.json call media.ingest_status '{"show":"demo"}'
```

在支持 stdio 的 MCP 客户端中，用同一个可执行文件、同一份清单和同一调用方身份启动：
`/绝对路径/mortise -config /绝对路径/examples/catalog/mortise.json mcp`。客户端会发现 `media.ingest_status`，用 `{"show":"demo"}` 调用它，和 CLI 一样得到 `verifiedEpisodes: 10`（虚构数据）。不要在真实配置中沿用演示令牌。

[接入合同与自动验收](docs/capability-runtime.md) · [服务研发入口](docs/service-development.md) · [局域网发现合同](docs/discovery-runtime.md) · [Web 网关兼容边界](docs/web-gateway-compatibility.md) · [示例清单](examples/catalog/mortise.json) · [研发与规范锁定](AGENTS.md)

基础 HEAD 尚未包含 `discover` 命令。以下仅描述未提交候选工作区中的实现：设置独立的 `MORTISE_NETWORK_PSK` 后运行 `./mortise discover --web` 可启动只读节点发现界面，默认随机回环 URL 只打印到 stderr；仅在明确接受同网段访问者可读取状态/拓扑时，才追加 `--web-bind 192.168.1.20` 这样的 RFC1918 IPv4 地址，不绑定 `0.0.0.0`。该控制台不启用业务能力代理，也不会读取 `MORTISE_TOKEN`。参见[节点发现合同](docs/discovery-runtime.md)和[服务研发入口](docs/service-development.md)。
