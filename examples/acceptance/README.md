# 独立双机验收项目

队友首次接入请看[两个 Runner 的试用入门](TEAM-TRIAL.md)，其中包含安装排查、离线回执故障命令和双机验收标准。

零 npm 依赖的 Node 小项目，仅用于 Coordica 真实 Agent/双机验收。先把本目录复制到隔离目录并初始化独立 Git 仓库，不直接在 Coordica 工作树或安装目录运行开发任务。

基线函数与 `node --test test/greeting.test.mjs` 已可运行。新任务见 `task.json`：规范化名字的 Unicode 空白、保留文字、拒绝非字符串。允许修改 src/**、test/**；tools/** 的 owner verifier 不在允许范围。

`node tools/verify-acceptance.mjs` 在初始基线上应失败，开发完成后应通过。中心必须在固定候选 C 上运行它，不能仅接受 Agent 的自测总结。所有文件无模型密钥或中心凭据。

中心启动与 Runner 初始化见项目 [README](../../README.md)。把任务保存为草稿，再由中心 owner 批准；中心最低检查应包含上述回归测试与独立 verifier，均由本机 Node 执行。

## 同机离线 Center 和 Runner 基准

Linux 上可用同一份编译后的 Coordica 启动真实的前台 Center 和 Runner。需要 Git、Node.js 和 Python 3。
执行夹具选择 **Codex**，通过 Center 的开发工具配置生效。样例 `task.json` 中的 dsh 默认项保留。

```sh
go build -buildvcs=true -o /absolute/path/coordica ./cmd/coordica
python3 examples/acceptance/tools/local-center-runner.py --coordica /absolute/path/coordica
```

脚本用私有临时目录和回环动态端口，复制样例并建立本地 bare 仓库。合成 Codex 只提供目录、初始化、规划和实施所需的协议。
脚本走实际 HTTP 基线确认、目标批准、Runner 配对、草稿创建及单独任务批准，保持自动化关闭。
任务使用 Center 当前配置的 Harness，检查实际领取的模型、effort、任务和 Run 身份。Runner 只获实施角色。
Center 在固定候选上运行两个样例检查，脚本停止两进程，再重新启动 Center 读回相同结果。
样例目标分支在验收前后保持同一提交。候选停在独立审查边界。

默认清理临时目录，成功输出一份脱敏 JSON。加 `--keep` 可保留私有临时数据库和诊断日志。
该目录包含一次性测试凭据，结果摘要足以作为共享证据。

本基准覆盖旧开发任务的本机执行路径，模型响应来自合成夹具。真实模型、认证和双机部署需另行验收。

## 默认关闭的 Codex 内测主机选择

仅在独立样例中用新数据目录运行 `serve --data <隔离目录> --codex-pilot-routing`。
保持工作台在本机。远端 Runner 走独立 Runner HTTPS 监听器，用现有私网路径与配对流程。
保留现有基线确认、Owner 批准、项目暂停和节点能力检查。每台 Runner 使用自己的数据目录并设置容量 1。

在任务工作台新建样例任务时，可以给首次 Codex 实现选择固定 Runner。建议两个任务使用互不重叠的允许路径。
失联后先查看运行记录与停止证据。每项绑定任务只有一次实现领取。独立评审继续使用既有评审规则。
工作台「运行与节点」显示节点、Run 代次、停止和结果；审计记录 `task.approve` 与 `run.claimed` 可计算排队时间。
绑定领取的原因记为 `owner_selected_runner`，失联和人工确认仍记在现有状态与审计中。

回退前在工作台暂停项目，等待各 Run 停止或保留失联待核实状态。关闭 Center 并移除启动参数后，绑定任务不再获得新领取或续约。保留实验数据目录供读回。若使用旧二进制，改用新的隔离目录，旧版本无法识别绑定字段。

```sh
python3 examples/acceptance/tools/local-center-runner.py --coordica /absolute/path/coordica --codex-pilot
```

这条同机验收走编译后的 Center、Runner 和 HTTP 入口，并重启 Center 读回结果。工作台有独立的表单回归。
执行仍使用现有 Codex `exec` 路径和合成对端。原生 app-server、真实模型与 Windows/macOS 双机并发均需单独验收。

实现前固定参考版本。T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT，T3 Tools Inc.）的
[EffectOutbox.ts](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/server/src/orchestration-v2/EffectOutbox.ts)
和
[Orchestrator.receipt-race.test.ts](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/server/src/orchestration-v2/Orchestrator.receipt-race.test.ts)
展示事务内唯一领取和并发重放归属。在 Coordica 的既有领取事务中增加范围检查，继续复用原有 Runner 组。
Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT，Lovecast Inc.）的
[agent-session-restart-reconciliation.ts](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/main/runtime/agent-session/ownership/agent-session-restart-reconciliation.ts)
和
[agent-session-record-store.test.ts](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/main/runtime/agent-session/records/agent-session-record-store.test.ts)
展示在确认现有代次后处理重启，以及超时不足以分配新归属。Codex 内测 Runner 在启动前重新取得 Center 的当次许可。
两个参考项目的调度实现与代码都未引入。
