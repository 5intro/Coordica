# Center 和 Runner 通过中继接入

两台电脑各用同一提交构建的 `coordica`。由可信操作员[初始化中继](../relay/README.md)，只需在那里填写中继的域名或 IP，默认端口 9443。**私下**分别交付 `center.json` 和一机一份的 `runner.json`。这两个文件含各自的私钥，按中继指南核对本机文件权限，不贴到工作台、聊天、Git 或日志。

在各自的私有工作目录执行以下命令。示例假定程序在 PATH 中。两端都只主动连接中继，无需给任一台电脑开入站端口。

## Owner

把 `center.json` 放在新工作目录，运行

```sh
coordica serve --relay-config center.json
```

在本机打开 [Runner 配对与接入](http://127.0.0.1:8080/#connection)，按启动提示在本机完成 Owner 登录。核对「中继模式 · 无入站监听」，填写节点名称，点「生成并复制一次性邀请」。把这份有效期 10 分钟的一次性邀请通过可信私密渠道交给指定队友。它只提供中心公开证书、指纹、配对信息和版本，不含任何私钥或 Owner 令牌。

## Runner 操作者

把本人专用的 `runner.json` 放在新工作目录。将 Owner 给的完整 JSON 保存到同目录的私有文件 `invite.json`（UTF-8，无 BOM）。在有效期内执行一次

```sh
coordica pair --relay-config runner.json --invite-file invite.json
```

看到 `Runner paired` 后记下节点 ID，删除邀请文件并清空剪贴板。此时才启动 Runner

```sh
coordica runner
```

打开启动时打印的本机工作台地址（默认 <http://127.0.0.1:8081>），与 Owner 核对同一节点 ID 和新心跳。工作台没有远端管理入口。确认工具能力、项目与任务授权后再派单。

## 重启与异常

每次由操作者手动启动，不要求双方启动顺序一致；先启动的一方等待对方恢复。无需再次配对，也不启用开机或登录自启动。重连后核对原节点 ID、原 Run 与回执，不另发任务。

- Center 每次都在原目录运行同一条 `serve` 命令。保留 `.coordica-center`（含自动生成的 `relay-tls`）和 `center.json`。默认 `https://center.coordica.invalid` 仅用于内层 TLS 身份校验，无需配置 DNS。证书有效期一年，须在到期前安排维护。已有数据缺少证书时停止启动，恢复原身份后再试。
- **内层证书换证**　邀请配对固定原 Center 叶证书。换中继文件不能延长这张证书的有效期，目前也没有为原登记自动换证的入口。请在到期前暂停派发，核对所有执行已静止且回执已送达，保留原数据和备份，安排停机、换证和新节点登记。未确认的原 Run 必须先查清，不能用新身份替代。
- Runner 日常只在原目录运行 `coordica runner`。保留 `.coordica-runner` 及原位置的 `runner.json`。前者包含节点登记、未送达的回执和任务状态，后者用于连中继。不要混用、覆盖或与另一节点共享。换工作目录时用 `--data` 指向原数据目录。
- 初次配对结果未知，先请 Owner 核对原节点和本地登记。已登记的节点只恢复原连接。证书不符、过期或中继断开时不会自动改走直连。失联先查双方服务和原 Run，不能据此认为执行已停止或需要再派。
- 需要自备内层身份时，Center 同时指定 `--runner-url`、`--tls-cert` 和 `--tls-key`。邀请校验指纹并固定该叶证书。也可按传统方式为 `pair` 显式指定 `--center`、`--ca`、`--name` 和 `--code-file`，保留 `--relay-config`，省去 `--invite-file`。中继与直连监听互斥，不承载 Owner 管理、聊天凭据或实验性本机 DSH 续接。

维护者可执行 `go test -race -run '^TestRelayCLI' ./cmd/coordica` 验证两种接入方式和换目录重启。设计对照 [T3 Code 的端点发现及测试](https://github.com/pingdotgg/t3code/tree/66cc44d75b95b76933443b6864054a5354d52c27/packages/client-runtime/src/relay)及 [Orca ADE 的重连与送达不确定性测试](https://github.com/stablyai/orca/tree/387ffc7012111f829e79d22b80f17fad5786cdc5/mobile/src/transport)。这里沿用固定身份核对与保留未确认回执的原则，无云账号发现、自动切换直连或自动重新配对。
