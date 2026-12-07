# 验证矩阵与云端交接

2026-11-02 准备时工作修订为 R2026-11-02.6（仅本地），公开基线为 R2026-11-02.5；当前合入状态见 [ROADMAP](../ROADMAP.md)，旧批次保持原始基线。
本文是验收计划，不表示测试已经运行。
测试要验证实际失败模式，不能只覆盖结构体序列化或 mock 出“成功”。
命令清单由具体实现确定；下列场景编号应进入测试名称/报告，便于逐项追踪。

## 场景矩阵

| ID | 场景与刺激 | 通过证据 / 失败条件 | 主要任务 |
| --- | --- | --- | --- |
| V01 | 不存在的二进制、旧版本、已安装未登录、目录失败、显式模型、未知能力 | 各事实分别返回；无静默替换；未知不满足必须能力；精确版本记录 | C01、C09 |
| V02 | 在无 `.git` 的临时目录读取一份夹具并返回摘要 | 无 Git 初始化、提交、Candidate 或开发验收前置；实际结果与夹具一致 | C02、C17 |
| V03 | 新建会话、两轮交流、释放、合法恢复、错误节点/profile 恢复 | 逻辑/原生身份可追踪；恢复不自动重放上一条工作；不兼容明确拒绝 | C03、C07–C08 |
| V04 | 长任务期间 queue、steer、interrupt；Turn 结束与消息同时到达 | queue 不打断；steer 针对正确 Turn；不支持或 stale 明确拒绝；中断不暗中排新轮 | C05 |
| V05 | 断开 UI/流、事件重复/乱序、旧代际事件、慢订阅者、游标过期 | 后台继续；补取/去重；关键事件不丢；旧事件不能推进新 Run；有界磁盘和明确补救 | C04 |
| V06 | 真实原生提问/审批；并发相反答复、重复点击、过期/取消、权限撤销、重启失效 | 唯一有效答复；正确 native request；旧版本拒绝；已保存与原生已接收分别记录 | C06 |
| V07 | 同 harness 两实例共享 profile；认证切换与启动竞态；跨应用读写/回执重放 | 不假设账号隔离；共享域互斥；无串会话和越权读取；敏感凭据不进入通用事件 | C10 |
| V08 | 两 Runner 竞争、容量满、依赖未就绪、过期心跳、优先级饥饿 | 单次领取；结构化等待原因；不错误换模型/节点；有界公平等待；保留 unknown 占位 | C11 |
| V09 | Center/Runner/原生进程分别重启；启动/落盘间崩溃；丢 ACK；PID 复用 | 分类仍运行/已停/可恢复/未知；外部影响不重复；恢复与重试计数独立；停止证据可信 | C12 |
| V10 | 实际读取测试 MCP 工具、加载 skill、浏览器/图像/Computer Use 专项 | 不以目录名称判定通过；工具确实执行并有回执；未支持/未授权项目明确标注 | C09 |
| V11 | 原生主控和程序各委派一次；子任务完成重复回传；依赖环、超限派生、父取消 | 同用例、唯一调度归属；幂等唤醒；权限不扩大；逐子项停止事实；不可观测子树标记 | C13 |
| V12 | 协议返回额度不足、有/无 reset_at、陈旧用量、到期前授权撤销 | unknown 保持未知；配置允许才恢复；不轮换绕限额；不把过期用量当实时余额 | C14 |
| V13 | 两应用通过公开 API/CLI/MCP 运行；版本冲突、未知扩展、越权引用 | 相同用例规则；无内部 DB 依赖；schema/错误兼容；扩展不提高权限 | C15、C17 |
| V14 | 开发与非开发各一条黄金旅程，两种 harness 使用同一客户端契约 | 开发有固定候选验收，非开发无 Git 条件；公共客户端无需协议品牌分支 | C07–C08、C16–C18 |
| V15 | 旧项目升级、回滚、新旧执行入口切换、候选/main 改变、旧回执 | 不双派工；旧授权/候选终检不弱化；迁移可追踪；活跃新会话不会被旧程序误接管 | C16、C18 |
| V16 | 无聊天客户端的程序提交；事件/人工回答唤醒；重复触发、会话释放、Task 取消后迟到输入 | 任务独立存在；会话结束不终结任务；上下文不授予权限；同一 WakeIntent 不重复派工；取消任务不被旧消息重开 | C02–C06、C11–C13、C15、C17 |
| V17 | 一任务多项待处理、共享实例故障、正常等待、跨应用查询、并发/过期处理、投影重建及开发业务池迁移 | 来源唯一且可重建；正常等待不误报人工审批；旧请求不影响新 Run；读写均鉴权；清除视图不解除条件；通用任务无需求/审查池前置，旧开发门禁与历史仍有效 | C02、C06、C11–C17 |
| V18 | 调用方明确指定 harness/实例；同线程两次 Run 的 provider/原生绑定；未知实例和不支持操作；无 Git 的最小纵向离线链路 | 不自动选优/换品牌/改模型；逻辑记录不冒充原生迁移；先验证必要原生端口，再接统一记录；交接/父子/额度策略/完整 UI 不作为首版前置 | C01–C08、C15、C18 |
| V19 | 同一 Task 换入口/释放 Session 后读取上下文；context/continuation 输入；重复事件与回滚；多个显式执行者/独立 Session、结果归属与上下文 CAS；结果/答复/迟到回调唤醒 | 任务材料与版本不丢；context 不扩权或启动；唯一控制负责人/单写；每次 Run 固定目标；提交后执行且 Wake 去重；旧回调不启动新 Run；等待不空转；不迁移隐藏状态 | C02–C07；DeepSeek 最小机制映射 |

V17 分层验收：C02/C06 验证来源身份与请求版本；C11–C14 验证等待分类、共享实例及恢复事实；
C15/C17 验证按权限查询、重建一致性和处理竞态；C16 验证需求/审查应用边界与旧证据可追溯。
任何阶段只报告实际覆盖的子场景，不用视图 mock 代替原生答复或恢复证据。

R101 首期范围：V18 验证显式目标和两种 harness 的必要控制共性；V19 只取 TaskContext 持久、
版本/来源、单次 Run 归属、重复/迟到输入和原生回调围栏。
多执行者协作、结果自动汇总、自主事件 Wake 派工、复杂父子依赖和跨 harness 接力场景后置，不作首期通过前置。
显式排队的下一条输入及原生审批答复仍按 V04/V06 验证，不能把它们扩大为自主调度能力声明。

R102–R104 复用现有场景，不增加一套验收平台：

| 现有场景 | 后续离线验收需覆盖的差异 | 证据边界 |
| --- | --- | --- |
| V01 / V18 | 同一公共客户端选择两个 provider；同 ACP 机制但能力不同、版本不兼容、未知方法和配置拒绝 | 固定 provider/协议/平台/配置与四态；同协议不继承通过，不换品牌/模式规避拒绝 |
| V03–V05 / V14 | 相同会话/轮次/事件契约分别映射 app-server 与 ACP；原生 ID、错误、queued/ACK、停止层级可追踪 | 同契约夹具分 provider 报告；无真实录制就标手写模拟，不宣称原生行为已验证 |
| V06 / V18 | 后续 Claude 选择 bypassPermissions、不选择该模式、原生拒绝/生效未知；问题与工具审批分开 | 所选/生效模式及来源可见；不自动加禁用 AskUserQuestion，不把无审批提示计为审批闭环通过 |
| V01 / V06 | 恢复/配置变化不扩大 Task 或实例访问权限，过期回答拒绝；跳过原生审批不绕 Coordica 门禁 | 只验证配置和控制契约；不更改当前云端权限或真实调用，不把离线检查写成已通过这些运行场景 |

最小 provider 档案记录实际版本、原生方法/模式、四态/条件、证据来源及失效条件。
同一场景套件逐 provider 执行，不要求能力完全对称；未支持项需有声明/版本证据及拒绝路径。
未来经单独授权获取的真实 transcript 可脱敏固化并经实际适配器重放；不能把手写帧称为原生录制。
本轮仅核查上述计划、来源与映射，没有新增运行态验收通过结论；Claude 仍是后续准备，C08 保持 Antigravity ACP。

## 每种 Harness 的实测记录

首批建议 Codex 与一种 ACP harness；具体版本由 C01 决定，以下均为待测。
当前候选及官方接口证据见 [C01 复核](C01_REVIEW.md#3-原生接口与本机版本)。
Antigravity 纳入 ACP 候选；其桌面版安装事实不填充下面任何实测结果。
“不支持”需要协议/版本证据以及客户端拒绝场景，不能直接写成通过支持性测试。

| 行为 | Codex / 版本待定 | ACP harness / 类型和版本待定 |
| --- | --- | --- |
| 启动与实际工具调用 | 未测试 | 未测试 |
| 同会话第二轮 | 未测试 | 未测试 |
| queue / steer / interrupt | 未测试 | 未测试 |
| 原生提问和答案回传 | 未测试 | 未测试 |
| 原生工具审批和回传 | 未测试 | 未测试 |
| 中断当前轮与释放会话 | 未测试 | 未测试 |
| 原生 resume 与交接新会话的区分 | 未测试 | 未测试 |
| UI/网络断连后补取 | 未测试 | 未测试 |
| 服务/节点重启后对账 | 未测试 | 未测试 |
| 真实限额/用量报告（若可获得） | 未测试 | 未测试 |
| skills/MCP 生效范围 | 未测试 | 未测试 |
| 浏览器、Computer Use、图像分别验证 | 未测试 | 未测试 |

Antigravity 专项（归 C08/C09/C10，当前全部待验证）：

- 固定官方 ACP 服务端发行包/摘要/平台，与桌面版、agy CLI 分开记录；原生认证引用不泄露凭据。
- initialize/config/session/permission 的实际 schema 与协商；未知方法明确拒绝，不能因 ACP 同名就视作兼容。
- 两轮、恢复、取消、请求及回答用同一场景套件；原生提问扩展缺失时诚实标注，不从工具文本猜测问题。
- 若使用 stream-json CLI，验证 result/工具拒绝/退出码分别处理，以及不支持控制消息的拒绝路径。
  不通过跳过权限伪造审批支持，不以全局 latest conversation 选择替代固定会话 ID。
- 模型/effort、生效 MCP/skills、浏览器、共享认证域与进程停止各自记录；未测就是未测。

第一阶段至少一次真实提问和真实权限请求成功闭环，同时测试拒绝。
本批未获真实调用授权：先交付同契约的离线纵向夹具，真实出口保留待验证，不因此停止获准的离线实现。
首版基本公共接口/诊断的验收不等待上层应用迁移、完整业务 UI、复杂父子编排或额度策略。
无法安全触发真实限额时用协议夹具验证错误处理，并明确“真实限额未观察”；不故意耗尽订阅来制造证据。
故障注入应使用隔离测试目录/假外部服务，真实工具验证使用 Owner 允许的本地无害夹具。
真实 OS/tool 组合未测就是未测，Linux 云端通过不能替代 macOS/Windows 的进程停止证据。

## 证据与完成门槛

每次记录：任务/场景编号、候选完整 SHA、需求版本、UTC 时间及展示时区、OS/架构、harness/协议版本、
实例配置摘要、认证方式名称（无凭据）、运行 ID、命令、退出码、关键原始输出引用、预期/实际和审查结论。
实测结果按 supported/unsupported/conditional/unknown 分别落档；fixture、编译和真实调用分列。
截图和模型总结可以辅助解释，不能替代结构化请求/执行/停止事实。
含私有输出的证据放受控存储，仓库仅放脱敏摘要、摘要 hash 和访问引用；云端无法取证就保留待验证状态。

普通回归不能隐式启动模型。当前 `internal/agent/live_test.go` 通过 opt-in 才真实调用，未来套件保持这一原则。
每个实施切片跑受影响 Go/协议/迁移回归；前端变更跑原生 typecheck 和相关测试；交接前运行 `make quality`。
契约或生成器变化跑 `make generate` 并检查无意外漂移。涉及公共边界时按项目 CI 跑集成检查。
不为文档更新虚构功能测试；当前规划交付只验证链接、需求覆盖、计划依赖和质量检查。
首个切片将 V02–V06、V09、V14、V16–V17 按 [C01 的拆分表](C01_REVIEW.md#c02c08-拆分依赖与验证)分层覆盖；
C07/C08 才做取得授权的真实垂直验证。C01 本轮只读复核不代表这些场景通过。

## 云端交接

1. 将 ROADMAP、planning/ 及相关入口改动提交到可供云端访问的分支；提交/推送不是本次已完成动作。
2. 云端先读取 AGENTS、ROADMAP、需求基线、设计、审计、验证、TASK_DRIVEN、POOL_BOUNDARIES、PROGRESS、QUALITY、AGENT、REVIEW、SECURITY。
3. 记录实际 HEAD、分支、dirty 状态、Go/Node 版本和测试命令可用性；对照审计基线重查相关代码。
4. 查找实际实施授权；没有时继续审计和方案准备，不能把旧 Phase A/B 或本计划当启动授权。
5. 先完成 C01：核实官方程序接口和订阅支持范围，记录资料日期。T3 与 DeepSeek 按 AUDIT/TASK_DRIVEN 的固定版本复核，源码已确认但真实执行尚未验证。
6. 云端默认先做离线协议夹具与状态机测试；真实 harness 必须具备官方允许的认证、工具环境和相应运行授权。
7. 不依赖本地绝对路径、被忽略 docs、临时解包文件、桌面 App、生产数据库或登录目录。需要的公共夹具必须进仓库。
8. 确定切片范围和接口，再按宿主资源决定并发；受影响同一状态机/迁移文件串行集成，避免双写。
9. 每次 PR/交接固定候选和相关证据，更新任务表和 PROGRESS。CI 或真实环境不足时保留待验证，不标完成。
10. 部署、发布、配对新节点、恢复已有项目或开启自动派发，仍按明确授权单独执行。

云端第一条工作指令可使用以下模板；授权栏必须由 Owner 明确填写，不能自动沿用示例：

```text
需求基线：R2026-11-02.3
阅读入口：AGENTS.md、ROADMAP.md、planning/ 下各文档及质量/安全规则。
本次任务：C__；授权范围：<Owner 明确指定>。
先记录 HEAD/dirty 状态，核对 planning/AUDIT.md，维护同一任务 ID。
不改变其他任务的验收；方案冲突以需求基线为准并记录决策。
交付：实现/文档、适用测试、固定版本证据、计划状态与下一步。
真实 harness 调用、订阅消费、节点/业务运行授权：<Owner 明确指定或未授权>。
```

## 后续任务记录模板

```text
任务 ID / 需求编号 / 需求版本：
状态 / 负责人 / 更新时间：
实施授权来源和范围：
输入基线 SHA / 输出候选 SHA / PR：
实现范围与关键决策（链接 DESIGN 段落）：
接口与数据迁移/回滚影响：
验证场景 / 命令 / 退出码 / 证据引用：
真实 harness 的版本、平台、认证方式与能力边界：
审查结论与已处理问题：
未完成项 / 阻断条件 / 可继续的独立工作：
下一步 / 是否需要 Owner 决策：
```

## Codex 内测节点路由

- 工作台测试覆盖默认隐藏、选择兼容 Runner、拒绝过期选择。Center 回归在同一 SQLite 项目中并发请求两个绑定任务，核对一项一次、所属节点、外来回执拒绝、失联后历史读回和无再派发。Runner 对启动许可有独立回归。
- 编译后的 Linux Center/Runner 以回环合成夹具跑同机固定领取、结果保存及 Center 重启读回。复验命令见[独立样例](../examples/acceptance/README.md)。
- 双机验收另以真实 Windows 与 macOS、两个独立配对节点/数据目录、两个无重叠样例任务为前提。分别记录 Center 占用区间及原生进程存活证据；只有在同一观察窗口核对两个进程身份和 Run 才能确认进程重叠。断开一端的完成回执后，核对另一端照常完成、原 Run 无重复执行。[队友复跑入口](../examples/acceptance/TEAM-TRIAL.md)列出具体命令与证据。重开独立工作台查相同结果，记录每项 Run 数量。夹具结果只证明协议与生命期。

## Runner 本机需求回执

- 2026-12-04，在主干 `b087f0dfcecc833d5f5f176e20512bb2cab8af22` 的编译版上，用云端 Chromium 打开配对 Runner 的本机工作台。正常提交、Center 落盘后丢弃回执再原页重试、Center 落盘后丢弃回执再重新加载三条路径都通过。Owner 在需求池看到同一需求 ID 与节点 ID。审批前 Task、Run、候选均为零。
- 在同一入口阻断请求后，旧版提示刷新，重新加载清空了尚未提交的输入。修复版提示先查本机记录或留在原页按原文手动重试。复验覆盖上述三条路径及请求未到达时的原页重试。原页重试保留原请求体与幂等键，未增加自动发送或浏览器正文存储。合成项目只验证需求入口，未调用真实模型。
- T3 Code MIT（T3 Tools Inc.）固定在 `66cc44d75b95b76933443b6864054a5354d52c27`。阅读 `apps/web/src/composerDraftStore.ts` 和 `apps/web/src/composerDraftStore.test.ts` 中恢复失败草稿且保留另一草稿的用例。借鉴保留原输入的行为，本片继续使用现有表单内存与幂等逻辑，避免引入跨重载存储或恢复到另一会话。[实现](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/web/src/composerDraftStore.ts) · [测试](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/web/src/composerDraftStore.test.ts)
- Orca ADE MIT（Lovecast Inc.）固定在 `387ffc7012111f829e79d22b80f17fad5786cdc5`。阅读 `mobile/src/session/native-chat/composer/delivery/` 的 `use-mobile-native-chat-unconfirmed-sends.ts`、`mobile-native-chat-offline-sends.ts` 和 `use-mobile-native-chat-offline-sends.test.ts` 中未确认队列项交还给用户的用例。借鉴先检查记录再由用户行动的提示，需求提交沿用 Center 的正式回执与幂等键。未引入文本回声匹配、离线队列或参考项目源码。[实现与测试](https://github.com/stablyai/orca/tree/387ffc7012111f829e79d22b80f17fad5786cdc5/mobile/src/session/native-chat/composer/delivery)

## Runner 需求的目标授权提示

- 基线 `24393f8c7e9fc3709b109d2fe19174e732772607` 的 Owner 工作台将目标外需求的批准失败显示为 `task requirement outside goal`。将原需求纳入目标、完成新目标授权与评估后，批准成功但任务仍受 `goal_changed` 暂停，工作台显示原始状态码。复验使用编译后的 Center、配对 Runner、Chromium 和本地执行夹具。
- 精确的目标外需求分支继续返回 `409 scope`，并指出关联原需求、重新授权和评估的工作台入口。路径越界等其他范围拒绝保留各自原因。任务按当前已准入目标获批且仍因目标改版暂停时，任务详情提示点击「恢复」。验收核对拒绝后零派发，批准后暂停仍生效，手动恢复后同一任务只领取一次。
- T3 Code MIT（T3 Tools Inc.）固定在 `66cc44d75b95b76933443b6864054a5354d52c27`。阅读 `packages/client-runtime/src/connection/errors.ts`、`errors.test.ts` 与 `driver.ts` 对主机凭据拒绝和时钟偏差的区分，参考只在确切原因上提示相应操作。连接重试及配对机制与本产品的目标授权不同，本次沿用现有作用域校验和错误码。[实现](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/packages/client-runtime/src/connection/errors.ts) · [测试](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/packages/client-runtime/src/connection/errors.test.ts)
- Orca ADE MIT（Lovecast Inc.）固定在 `387ffc7012111f829e79d22b80f17fad5786cdc5`。阅读 `src/renderer/src/components/bots/github/GhSignedOutLine.tsx` 和 `gh-signed-out-host.test.tsx)，参考从当前状态确定阻断发生的位置和手动操作地点。它处理 GitHub CLI 登录，本次只解释现有任务暂停状态，未迁入登录命令、鉴权流程或上游代码。[实现](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/renderer/src/components/bots/github/GhSignedOutLine.tsx) · [测试](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/renderer/src/components/bots/github/gh-signed-out-host.test.tsx)

## 团队试用构建来源

- `v0.2.5-dev` 的标签为 `8313d7b550d484785479e29a1f6566ebe2a0f02a`。后续主干构建也可能显示 `0.2.5-dev`。CI 沿用各平台的 Go 构建，通过可执行文件头及 Go 内嵌构建信息核对平台、完整提交 SHA 和干净工作树，再执行 `version` 及 `serve`、`pair`、`runner` 的帮助入口。校验通过后记录二进制 SHA-256，供试用交接校对。冒烟测试只读参数。
- T3 Code MIT（T3 Tools Inc.）固定在 `66cc44d75b95b76933443b6864054a5354d52c27`。查阅 `scripts/build-desktop-artifact.ts` 和 `scripts/build-desktop-artifact.test.ts` 中对实际归档字节生成摘要、拒绝错误摘要或版本的用例。采用核对实际产物的做法，使用现有 CLI 构建和包验证，桌面及 WSL 打包并不适用。[实现](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/scripts/build-desktop-artifact.ts) · [测试](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/scripts/build-desktop-artifact.test.ts)
- Orca ADE MIT（Lovecast Inc.）固定在 `387ffc7012111f829e79d22b80f17fad5786cdc5`。查阅 `config/scripts/orcad-distribution/server-artifact/` 下的 server 打包及启动冒烟，以及 `config/scripts/release/javascript-artifacts/release-javascript-parity.test.mjs` 中拒绝错误资产引用的用例。参考对实际 CLI 与资产字节的检查，CI 使用现有 CLI 帮助参数，另用一次性回环 Center 核对嵌入工作台。[冒烟源码](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/config/scripts/orcad-distribution/server-artifact/smoke-orcad-server-artifact.mjs) · [资产测试](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/config/scripts/release/javascript-artifacts/release-javascript-parity.test.mjs)

## Windows Codex npm 启动参数

- 版本探测只使用 `--version`。显式思考强度原先经双引号编码，已解析的 Windows `.cmd` / `.bat` 安装入口会按现有规则拒绝参数。修复仅为这一路径中已校验的思考强度标识使用 TOML 字面字符串。原生程序保留原编码，沿用现有模型目录和批处理规则。
- Windows 回归从 PATH 发现本地 `.cmd`，通过 `%*` 转交到原生测试进程，核对版本、模型目录和实际执行参数。另验原生入口以及含双引号的其他参数仍在启动前拒绝。官方 Codex 0.163.0 在仅回环的隔离容器内以 `config/read` 验证单双引号均读回字符串 `high`，未启动轮次。[固定解析实现与测试](https://github.com/openai/codex/blob/83086188ae0614bd882818ff1aa23f3194962012/codex-rs/utils/cli/src/config_override.rs)
- T3 Code MIT（T3 Tools Inc.）在 `66cc44d75b95b76933443b6864054a5354d52c27` 只从特定 npm 原生程序 shim 提取 `.exe`，测试拒绝额外设置和 Node 脚本变体。本次保留已安装的入口，未采用 shim 内容解析或目标推断。[实现](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/packages/shared/src/shell.ts) · [测试](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/packages/shared/src/shell.test.ts)
- Orca ADE MIT（Lovecast Inc.）在 `387ffc7012111f829e79d22b80f17fad5786cdc5` 有识别 npm 的 `codex.cmd` 与拒绝变形脚本的测试，文本生成使用未加引号的 Codex 思考强度覆盖。本次在原入口发送显式 TOML 字符串，未解包 shim 或改变解释器查找。均未复制上游实现。[shim 源码](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/packages/process-host/src/windows-cmd-shim-resolution.ts) · [测试](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/shared/__tests__/process-host/windows-cmd-shim-resolution.test.ts) · [Codex 参数](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/shared/source-control/ai/generation/commit-message-agent-specs-primary.ts)

## Owner 审批前的任务契约

- 基线 `7519f9ecd897b185f015714138fc909e964e0380` 的编译工作台在 1440×1000 首屏已显示「批准执行」。同页的验收正文被面板裁切，允许路径需要下滚。新布局把目标、验收、完整允许路径和原有 Runner 绑定事实放进按钮前的核对区。较长的目标或验收通过原生展开控件读取全文，已指定但未出现在节点列表的身份以原 ID 显示。
- 隔离 Center 与合成对端的编译版 Chromium 复验在 1440×1000 首屏显示全部四项及随后批准按钮。在 390×844 打开两项长文本，核对全文与完整路径，键盘顺序先展开目标，再展开验收，再到「批准执行」。批准请求仍携带原草稿版本，Center 返回 `ready`，零新增 Run。未指定主机的正例显示按现有规则分配。
- T3 Code MIT（T3 Tools Inc.）固定在 `66cc44d75b95b76933443b6864054a5354d52c27`。审批对话框先展示项目命令全文，浏览器测试核对请求替换时证据和按钮不会错绑。这里采用证据先于操作的排布，沿用 Coordica 的草稿版本与批准入口。[实现](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/web/src/components/WorktreeLayoutApprovalDialogHost.tsx) · [浏览器测试](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/web/src/components/WorktreeLayoutApprovalDialogHost.browser.test.tsx)
- Orca ADE MIT（Lovecast Inc.）固定在 `387ffc7012111f829e79d22b80f17fad5786cdc5`。阅读原生审批卡、详情展开与测试对请求描述、默认选项焦点和回车行为的覆盖。本次借鉴显式读取长内容，避免自动将焦点移到批准，使用普通页面和原生 `details`。来源均为设计参考。[审批卡](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/renderer/src/components/native-chat/prompts/NativeChatApprovalCard.tsx) · [详情](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/renderer/src/components/native-chat/prompts/NativeChatApprovalDetail.tsx) · [测试](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/renderer/src/components/native-chat/prompts/NativeChatApprovalCard.test.tsx)

## 任务的 Run、候选和停止证据

- 编译基线 `9a97e329c910804aef4cbf9f5465e78b7b4538e5` 的普通任务列表链接能打开准确的失联 Run 和固定候选。任务详情只在技术区显示 ID，执行历史没有详情入口。运行列表的「未确认静止」和「确认已停止」挤在同一行。
- 任务详情优先链接同任务的当前 Run，可在当前 Run 缺省时链接固定候选的来源 Run。对当前候选及执行历史各自沿用准确 ID，缺失或归属不符时不添加相应详情链接。失联 Run 用独立按钮打开原停止证据表单。复验使用编译版 Chromium 和隔离样例，区分 Runner 回执未到与同一 Run 回执抵达，保留一次领取和原版本证据提交规则。
- T3 Code MIT（T3 Tools Inc.）固定在 `66cc44d75b95b76933443b6864054a5354d52c27`。关联线程用稳定的环境与线程 ID 定位，测试覆盖未加载的远端父线程与迟到读回。停止测试区分动作发出与仍在等待的状态。此处采用明确身份和状态分离，沿用 Coordica 已有页面和版本化停止证据，不引入远程查找或自动中断。[关联与测试](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/web/src/components/chat/ThreadRelationshipsControl.remote-parent.browser.test.tsx) · [关联源码](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/web/src/components/chat/ThreadRelationshipsControl.tsx) · [停止控件](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/web/src/components/chat/ComposerPrimaryActions.tsx) · [停止测试](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/web/src/components/chat/useThreadLifecycle.browser.test.tsx)
- Orca ADE MIT（Lovecast Inc.）固定在 `387ffc7012111f829e79d22b80f17fad5786cdc5`。自动化详情按 Run ID 和来源读取；深链接测试核对 `runId`，任务操作测试区分可读的行与具备 Stop 权限的行。借鉴用固定身份读回以及分离操作和状态，未采用工作区切换或上游停止机制。两者均为设计参考。[详情读取](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/renderer/src/components/automations/runs/use-full-automation-run.ts) · [深链接测试](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/renderer/src/components/bots/bot-automation-open.test.ts) · [停止权限测试](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/renderer/src/components/native-chat/tools/tasks/NativeChatStructuredSessionStatus.test.tsx)

## Runner 首屏需求回执

- 在编译基线 `016a344fec7028dd07d2f192323cb8d6b39d97a4` 的 390×844 浏览器里，刷新回到「本机活动」，需求 ID 需切至「提交需求」、下滚并展开技术详情。新版在提交页展示本次确切回执，在本机活动展示 Center 读回的最新本机记录。复制只使用该记录的需求 ID，失败时保留手动复制入口。
- 隔离 Center、配对 Runner 与编译版 Chromium 验证提交和刷新后复制到同一 ID。阻断请求的同名草稿保留原输入，最新已存记录未被当成本次回执。Center 已落盘但应答丢失时，仍提示未收到提交回执，可从最新本机记录读出真实 ID。三次人工提交尝试共两次到达 Center，刷新和复制均没有发出 POST，未新增 Task、Run 或候选。沿用 #56 的原页幂等重试和刷新清表单，不写入新持久存储。
- T3 Code MIT（T3 Tools Inc.）固定在 `66cc44d75b95b76933443b6864054a5354d52c27`。阅读剪贴板帮助函数与测试对原始文本和拒绝写入的覆盖，及失败草稿恢复对独立草稿的保护。采用明确的复制回执和失败反馈，使用本机纯文本剪贴板与现有表单内存，避免引入剪贴板多格式桥接、草稿迁移和上游代码。[复制](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/web/src/hooks/useCopyToClipboard.ts) · [复制测试](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/web/src/hooks/useCopyToClipboard.test.ts) · [草稿测试](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/web/src/composerDraftStore.test.ts)
- Orca ADE MIT（Lovecast Inc.）固定在 `387ffc7012111f829e79d22b80f17fad5786cdc5`。移交未确认发送时保留暂停，测试覆盖页面重挂载时不重复发送。采用将确认与历史读回分开的做法，Coordica 以本机节点的正式记录为准，沿用已有 HTTP 幂等行为，无正文回声匹配、离线队列或自动重发。[未确认发送](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/mobile/src/session/native-chat/composer/delivery/use-mobile-native-chat-unconfirmed-sends.ts) · [队列测试](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/mobile/src/session/native-chat/composer/delivery/use-mobile-native-chat-offline-sends.test.ts)

### 配对节点断连与撤销后的工作台提示

- Linux 云端回环，Chromium 分别打开 Owner 和队友工作台。Owner 签发带到期时间的一次性配对码，新的 Runner 使用该码加入。暂时中断 Runner 到 Center 的连接返回 `502 center_unavailable`，队友看到上次读取的状态。恢复连接后同一节点返回 200。
- Owner 确认撤销后，Runner 心跳收到 401 并退出。在基线 `4f1d116fce8dcba50f687cc8078c5a873b291878` 上，此时已打开的本机页提示「无法连接中心」，而 Center 可正常读取。修正后页面提示先检查本机 Runner，再由 Owner 核对配对。Owner 刷新可读回已撤销和再次接入步骤。Runner 退出后，新打开的本机页无法连接。全程没有需求、任务、Run 或候选。跨机 HTTPS、系统服务管理器和模型调用未在本次验证。
- T3 Code（MIT，T3 Tools Inc.）固定于 `66cc44d75b95b76933443b6864054a5354d52c27`。参考 `apps/web/src/components/auth/PairingRouteSurface.tsx` 和同目录的 `PairingRouteSurface.browser.test.tsx` 对用户明确确认后才使用配对信息的处理。Coordica 沿用 Owner 签发与队友本机配对。
- Orca ADE（MIT，Lovecast Inc.）固定于 `387ffc7012111f829e79d22b80f17fad5786cdc5`。参考 `mobile/src/pairing/pairing-failure-message.ts` 及 `mobile/src/transport/relay/mobile-relay-reconnect-controller{,.test}.ts` 对连接中断与凭据被拒的区分。这里按本机页面实际得到的响应提示，未引入云中继、自动配对或重连策略。

### Owner 工作台的批准与领取记录

- 在 `79b693c4cd5caf2c344c8c0ba291a920bed146df`，已批准且尚无 Run 的任务仍提示「获批后由可用 Runner 领取」。普通实现 Run 的任务执行历史未显示领取方式。修正后的任务详情在原「执行历史」显示批准、实际领取节点和代次。领取方式取自匹配 Run ID 和节点的 `run.claimed`。快照只保留最近 150 条审计，缺少证据时保留未知。
- 在一个 Linux 云端 Center 配对两个 Runner，以 Chromium 保存草稿并批准。两例中 B 的领取请求均先到达，普通任务由 B 领取，固定 A 的任务由 A 领取。每项只有一个实现 Run 和一次合成子进程启动，Center 重启后用新浏览器读回同一领取记录。批准至首次领取按两条 Center 审计时间计算，可能包含暂停或等待前置条件的时间。Runner 接收分配至进程启动另用本机记录核对。这两例使用受控请求顺序，不用于估计生产耗时或节点评分。
- T3 Code（MIT，T3 Tools Inc.），`66cc44d75b95b76933443b6864054a5354d52c27`。对照 `apps/mobile/src/lib/threadActivity.ts` 和 `threadActivity.test.ts` 对 Run 身份及活动边界的处理。沿用按同一 Run 取证的方法，缺少中心批准或领取时间时不使用聊天事件估算。
- Orca ADE（MIT，Lovecast Inc.），`387ffc7012111f829e79d22b80f17fad5786cdc5`。对照 `src/renderer/src/runtime/web-session-tabs-sync/agent-status/agent-status-patch.ts` 和同目录的 `agent-status-patch-lineage.test.ts` 对主机归属与本地时间的处理。沿用主机身份约束，Coordica 的领取证据来自 Center，没有移植终端状态合并逻辑。
