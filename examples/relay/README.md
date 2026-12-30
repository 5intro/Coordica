# 自建 Coordica 中继

适合 Center 和 Runner 都只能向外连接的团队。准备一台双方都能访问的受控服务器，给中继专用的 DNS 名或 IP 和 TCP 端口。只有中继需要接收入站连接，两端各自的管理页仍留在本机。没有中继时仍可沿用原有[直连方式](../../README.md#network-reference)。

## 服务器操作员做一次

在与两端相同的源码根目录构建独立程序。

```sh
mkdir -m 700 "$HOME/coordica-relay-host"
go build -trimpath -o "$HOME/coordica-relay-host/coordica-relay" ./cmd/coordica-relay
cd "$HOME/coordica-relay-host"
```

将构建出的程序移到中继操作员的私有工作目录，在该目录用普通专用账号执行以下命令。示例域名换成实际可达的地址。不要把生成的资料放在仓库、共享盘或会同步的路径。

```sh
./coordica-relay init --host relay.example.org
./coordica-relay --config .coordica-relay/server.json
```

`init` 只创建新目录，不启动服务或设置防火墙。默认监听端口 9443，换端口请在初始化时加 `--port 端口号`。域名或非回环 IPv4 使用所有 IPv4 接口，IPv6 地址使用 IPv6 通配监听。仅本机试跑可用 `--host 127.0.0.1`，监听也只在回环。服务打印 `Coordica relay ready` 表示已监听。双方是否真正连通要看配对后原节点的新心跳。

| 生成文件 | 保管人 | 用途 |
| --- | --- | --- |
| `server.json` | 中继操作员 | 留在服务器，包含中继私钥、双方公钥证书和角色登记。 |
| `center.json` | Center 所有者 | 仅用于这台 Center 主动接入中继。 |
| `runner.json` | 第一位 Runner 操作者 | 只给一台 Runner，不能与另一台共用。 |

三份文件各含不同的私钥。由可信的操作员通过保密、可核验的渠道分别交付，接收后清除服务器上两份已交付的客户端文件。勿发送整个目录、贴到聊天或把内容写入日志。文件仅允许运行用户读取，类 Unix 系统保留 `0600`，Windows 保留当前用户专用且不继承的访问控制。收到后按[两端操作](../acceptance/RELAY-CLIENTS.md)分别加载。Runner 仍需要 Owner 的独立一次性邀请。中继无权签发 Owner、节点或模型凭据，内层 HTTPS 的 Center 私钥仅在 Center 上生成和保管。

### 收件人核对权限

只检查自己收到的那份文件。下面以 `runner.json` 为例，Center 换成 `center.json`。先确认文件是新接收的普通文件，保存在个人私有目录中。避免符号链接、共享副本及与节点数据目录中同名的 `.coordica-runner/runner.json` 混用。

- macOS / Linux 执行 `ls -l ./runner.json`，确认所有者是自己的运行账户，权限为 `-rw-------`。如仅需收窄这一份文件的权限，执行 `chmod 600 ./runner.json`，再检查一次。
- Windows 使用 NTFS，右击该文件，打开「属性 → 安全 → 高级」。确认所有者为自己的运行账户，继承已禁用，权限条目只有该账户的一条「允许 · 完全控制」。如需要调整，在这一份文件上先为自己添加显式完全控制，再禁用继承并移除继承项，核对无其他条目后应用。不要递归修改目录、接管他人文件或调整系统策略。组织策略不允许时请停下并联系管理员。也可用 [Get-Acl](https://learn.microsoft.com/en-us/powershell/module/microsoft.powershell.security/get-acl) 只读核对，例如 `Get-Acl -LiteralPath .\runner.json | Format-List Owner,AreAccessRulesProtected,Access`。

若文件曾被未授权者读取，应先撤销再签发。收窄文件权限无法撤回已经复制的密钥。

## 再接一台 Runner

在服务器的原工作目录执行以下命令。若初始化时指定了 `--data`，这里也指定同一目录。

```sh
./coordica-relay add-runner
```

命令打印新文件名 `runner-<标识>.json`，原接入文件保持原样。先安排无在途任务的窗口，停止并重新启动中继以加载新登记，再将新文件单独交给对应的 Runner 并由 Owner 签发新的邀请。验证每台 Runner 都有独立节点 ID 和新心跳。服务器不会代为重放请求。

## 运行与退出

- **边界**　两端仅拨配置中的固定 WSS 地址。外层 TLS 1.3 核验服务端名称、客户端证书、登记的叶证书 SHA-256 与角色。同组配对后只承载一条内层 HTTPS 请求。只有 Runner 注册、状态、需求提交和常规 Run 接口可用，不提供管理、聊天凭据、任意转发或自动直连回退。
- **容量**　快速初始化为单组，一台 Center 最多 8 条并发通道，每张 Runner 证书最多 4 条，最多登记 32 个 Runner。握手及登记核验阶段最多 96 个连接，单一 IPv4 地址或 IPv6 /64 网段最多 24 个。等待区满时只回收尚未开始 TLS 协商的连接，优先给占用较少的来源留机会；同一出口到达限额时仅可回收该出口的空闲连接。正在协商和已登记的活动通道不会因新连接被中断。无可回收连接时拒绝新连接，待握手结束或超时后可重连；同一公网出口的恶意流量仍可能造成暂时拥塞，不能视为完整的抗 DDoS 方案。通过核验后，Center 和 Runner 的活动通道各自独立限额，分别为 128 和 160。每条连接按方向限制单条二进制消息 32 KiB、总量 256 MiB，写入上限 15 秒，配对后最长 2 分钟且不超过证书有效期。原业务的较小上限仍生效。无持久消息队列。
- **断线**　Center 空通道等待 20 秒后续订，连接失败间隔从 1 秒增加至最多 10 秒。Runner 最多等 3 秒匹配空通道。断开时双方都应先核对原节点、Run 和待送回执，不能以超时代替停止证明或另派一次。停止服务使用正常中断或 SIGTERM。
- **撤销**　Owner 在中心撤销原节点。中继操作员同时移除 `server.json` 中对应的 `tenants[0].runners` 完整指纹并重启服务，留存证书指纹与实际节点的登记对应关系。末台撤销后停用服务。接入文件丢失或部署身份失信时，先停用旧登记，按新目录初始化并重新交付，不能靠删除文件副本撤权。
- **到期和维护**　外层中继证书有效期一年，不自动续签。仅更换中继身份且内层证书仍有效时，提前在新目录生成替代资料，计划停机切换，保留原 Center 数据、内层证书和 Runner 数据目录，核对原节点后再恢复。自动生成的内层 Center 证书也只有一年有效期，换证限制见[两端维护](../acceptance/RELAY-CLIENTS.md#重启与异常)。不同团队建议使用独立中继目录、账号、进程和端口，绝不共用身份。手工证书部署也必须使用不同角色、不同租户的独立叶证书。
- **日志**　服务仅输出启动、停止和配置错误。禁记请求、密钥、接入文件、邀请、配对码或内层内容。中继仍可观察连接来源、时序与流量大小。限制系统日志读取者，按团队批准的最短期限轮转清除。公网主机仍应按实际承载能力配备上游流量防护。使用支持 TLS 透传的网络路径，避免在其他代理终止双向 TLS。

## 维护者复验

```sh
go test -race ./internal/relay ./cmd/coordica-relay
```

测试用本机临时证书，覆盖自动登记、两种身份、独立租户、证书不符、中继断开和大响应。连接设计参考 [Cloudflare Tunnel 的出站连接](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/)及 [coder/websocket](https://pkg.go.dev/github.com/coder/websocket) 的消息限制与连接生命周期。T3 Code `66cc44d7` 的 `ManagedTunnelLimits`、`managedTunnelStartup` 及测试说明如何计入等待连接与重连退避。Orca ADE `387ffc70` 的 `splice-relay`、`splice-slot` 和 `harness-roundtrip` 测试展示了分角色会合和连接收尾。这里只借鉴这些约束，不沿用其云账户注册、令牌交换或回放机制。
