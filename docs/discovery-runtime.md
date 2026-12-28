# 节点发现与本机控制台 v0.2（L2 合同）

## 目标与边界

`mortise discover` 是与业务能力 CLI/MCP 分离的长驻入口。启动时必须通过 `MORTISE_NETWORK_PSK` 提供恰好 32 字节网络密钥的 64 位十六进制编码；缺失、长度错误或非十六进制一律拒绝启动。不得回退到 `MORTISE_TOKEN`、能力清单、默认密钥或日志输出。密钥由部署者安全分发给所有批准节点；mDNS 不保护候选信息，也不授予成员资格。

mDNS 只提供候选 peer ID/地址。候选必须经 libp2p private-network 传输与安全握手；只有本机网络层观察到已建立的连接，才计入直连拓扑。每条连接以 libp2p connection ID 独立计数；同一 peer 有多条连接时，关闭其中一条不会让 peer 离线，最后一条关闭才产生离线迁移。关闭后重新握手允许重新上线；旧连接的迟到断开只移除自己的 ID，不能清除新连接状态。连接不承载业务流量，不代理 `capability.Node.Call`，不接入上游能力；不做第三方接入、跨网段传播或身份目录。

## 入口与生命周期

`mortise discover` 默认不启动 HTTP 服务，保留既有 stdout JSON 事件：本机 ready 和每次新的在线迁移使用 `status: ready|joined`。诊断只写 stderr。`mortise discover --web` 才启动嵌入式控制台，默认监听 `127.0.0.1:0`；分配出的 URL 只写 stderr，不写入 stdout。仅显式附加 `--web-bind <IPv4>` 才绑定指定地址，且该地址必须属于 RFC1918 私网（10/8、172.16/12、192.168/16）；不支持任意接口或 `0.0.0.0`。例如 `mortise discover --web --web-bind 192.168.1.20`。该入口不读取能力清单，也不使用 `MORTISE_TOKEN`。HTTP 监听失败时必须关闭已启动的 mDNS 和 libp2p host。

私网绑定会让同一网络中能访问该端口的客户端读取节点状态与直接连接拓扑；这里没有额外用户认证。只有在节点所有者明确接受该网络边界、并由主机/网络防火墙限制端口可达范围时才启用。默认回环模式不变。

SIGINT/SIGTERM 时停止接受控制台请求，并在控制台 2 秒、发现服务 3 秒预算内清理控制台、mDNS 与 libp2p host。CLI/MCP 的其他命令不变。发现服务仍最多同时拨号 4 个候选；每个 peer 的单轮 flight 最多接纳 16 个额外等待者（首个拨号不计）。已满时不排队，候选后续提示可再次触发尝试。失败 flight 清理后，独立后续提示可新建拨号；已关闭的服务不接受候选，迟到拨号成功也不能重新加入。

## 快照与控制台信任边界

唯一动态端点为 `GET /api/v1/snapshot`。它返回同一把状态锁下生成的本机 peer ID、直接连接 peer 的连接数与最近发现时间、全部已知在线 peer 与最近 256 个离线 peer、有序事件及截断提示。事件最多保留最近 128 条；peer 离线缓存超过上限时先移除最旧记录，不驱逐在线 peer。没有拓扑地址、密钥、令牌、原始错误或业务数据。拓扑只画当前已握手的本机直接连接，不从候选地址或其他 peer 推断间接边。

控制台静态资源由 Go 二进制内嵌提供。默认仅绑定 IPv4 loopback；显式私网绑定时仅绑定一个 RFC1918 IPv4 地址。请求 Host 必须严格等于实际监听地址，非空 Origin 必须为同一 HTTP origin。只允许 GET，不开放 CORS；包含 no-store、nosniff、frame-ancestors none 和严格资源 CSP。失败请求使用固定错误文案，不将内部错误回显。浏览器快照请求失败时保留最后画面并标记读取失败，不将空响应伪装成离线节点。

## 验收

从仓库根目录运行：

```sh
go test ./...
go test -race ./...
go vet ./...
go build -o /tmp/mortise ./cmd/mortise
python3 -m venv /tmp/mortise-venv
/tmp/mortise-venv/bin/python -m pip install -r tests/requirements.txt
MORTISE_BIN=/tmp/mortise /tmp/mortise-venv/bin/python -B tests/test_entries.py -v
```

单元/集成用例要覆盖 PSK 不匹配、重复/并发候选、多个连接、末连接断开、重连和迟到断开；HTTP 用例覆盖 Host/Origin、方法、缓存与嵌框响应头、字段白名单、事件有界截断。CLI/MCP 测试必须使用独立进程确认默认 stdout/stdio 合同与 `--web` URL 仅写 stderr、关闭后端口释放。真实 mDNS 验收应在允许组播的同一网络中启动两个独立进程；浏览器验收用 Playwright 检查桌面和移动尺寸的空态、上线、断线和中断快照，并保存截图在仓库外。集成测试的进程内 mDNS 不等于真实多进程/操作系统组播证据。未执行的网络或浏览器验收必须明确报告未验证。

## 回退

这是独立包和独立命令。回退时移除 `discovery`、`internal/webconsole` 包及 `discover` 分支，并恢复由发现功能引入的模块依赖；恢复 README 和本合同。原有 `list`、`describe`、`call` 和 `mcp` 路径及回执合同不变。
