# 实施记录与决策日志

工作修订：R2026-11-02.6；当前已核 main 为 `c30d4e03e11aa4dbe8f680c7cbc014eda0fa0978`，初次恢复输入为历史。主表：[ROADMAP](../ROADMAP.md)。
仅记录已发生的工作和明确决策；不要将实施建议写成已授权事实。

## 当前状态快照（2026-11-04 UTC）

- 规划 [#29](https://github.com/5intro/Coordica/pull/29) 与C01文档 [#30](https://github.com/5intro/Coordica/pull/30) 已合并；父会话已核PR31及PR33–38分片合入当前mainc30。
  初次恢复输入efa及旧批次“open / denied / 待授权”为当时事实，不是当前main或发布状态。
- C01实例认证/真实调用仍待验证；main已含C02/C03/C07 core、C04存储与C08已声明选项子集，完整阶段验收未过，C05另分支、C06仍规划中。
  source、手写fixture、局部回归、本地review、正式门禁与真实验收分开，不据此标主任务完成。
- 产品检查点固定 [ab0e2068ee42face7516acfaa6fd559fc7ab0c11](https://github.com/5intro/Coordica/commit/ab0e2068ee42face7516acfaa6fd559fc7ab0c11)，
  父会话已用标准非 force push 同步到 [codex/cloud-checkpoint-20261104](https://github.com/5intro/Coordica/tree/codex/cloud-checkpoint-20261104)，并用官方 API 核准原哈希。
  这是备份分支，不是 main 合并、产品 PR 或发布；原十三条规划/实现分支与原始 SHA 保持。
- 父会话实时官方metadata已核 [PR31](https://github.com/5intro/Coordica/pull/31) 于05:43:53 UTC合并：head `84f01e2b46b1422a9eda8a3c7b8b497fd1325611`，merge `28e31b2dec29e2e37fffd993f98c0745fc3c496d`；
  [PR33](https://github.com/5intro/Coordica/pull/33) 于07:07:33 UTC合并：head `e4a64a829aa0cd34acbde72c99e8afe5fd892ac0`，merge `ed6e96f80c649468751ad62dce19c62700e27cb2`。
  旧draft发布记录属于这条历史发布链，不是当前独立文档分支的状态。
- 当前 `codex/progress-status-20261104` 只维护ROADMAP/PROGRESS，其它tracked对象精确mainc30；本片正式落main仍需独立docs PR的新head完整CI及正式双审。
  历史 local-only/no-PR 与10%暂停线已被Nov4用户授权覆盖，真实harness/部署/派发/定时仍未授权。
- 新环境当前 HTTP unrestricted/enforced、observations_current=true，VPN 未配置、TCP grants 为空；官方 Go 1.27.2 和已有依赖缓存可复用。
  ab0 在恢复后四包普通/竞态各172项及 vet/build/quality/八项漂移通过；全仓 mcpconfig 中立临时目录前提仍阻断。
  已知 `/tmp/.git`、`/workspace/.git` 标记仍在；只读复核，不删除、不重试只读目录、不绕守卫或改变网络/凭据。
- 当前允许受影响检查与质量通过后创建小范围 draft；最新 head 三平台 CI 和代码/安全正式明确结论仍是合并前提。
  本地明确 review 不等于 GitHub 正式两审，checkpoint 不等于 PR，真实 harness/部署/派发/定时仍未授权。

- 最新发布状态按父会话本次快照：PR31及PR33–38均已合并，mainc30整树精确efa6；PR38准确efa6六CI在attempt1全部success、正式双clear后于11:29:01 UTC合入，源分支保留。C08仍只partial offline与已声明选项子集，旧0a或历史pending结论不替代新head门禁；细节见末尾记录。
- 本合并协调会话继续遵守 `gpt-6.1-sol` / `ultra`，未作模型配置变更；C04 runtime事件接收/游标由另一独立会话独占。本片只维护ROADMAP/PROGRESS，不以施工声明作为源码测试或平台模型实测证明。
- 父会话告知C04事件 [PR39](https://github.com/5intro/Coordica/pull/39) 有未解决P1，相关被拦截核查继续停止；未验收、不据声明完成。本线程不读取、诊断或重试相关源码/测试/日志/审查细节。
- ACP cancel独立切片由另一会话独占，仅为任务分工声明；本线程不改其文件、不宣称已实现或实测。

以下批次按发生时的输入和结论保留；涉及当前状态，以此快照及最新追加证据为准。

## 授权记录

| 日期 | 来源 | 范围 | 不包含 |
| --- | --- | --- | --- |
| 2026-11-02 | Owner 本次聊天：审阅新需求、加入 T3 借鉴、写开发规划表并长期维护 | 静态审计、需求/方案/规划文件、维护与交接指引 | 新功能实施、真实模型调用、发布部署、节点授权或启动业务运行 |
| 2026-11-02 | Owner 指定 R2026-11-02.3，先做 C01 只读复核与 C02–C08 切片准备，并加入 Antigravity | 当前源码/dirty 核对、官方资料与安装元数据只读核查、规划交接维护 | C02–C18 实施、安装组件、真实 harness 调用、部署/重启或启动实验 |
| 2026-11-02 | Owner 追加：准备任务，创建绑定仓库的云端环境，6.1sol ultra 开发/自测/PR/自动审查/修复/合并，定时跟进至 merge | 本批 C01–C08 云端实现和离线回归、规划分支/PR、明确门禁通过后的合并、原云端会话续工与监控；C09–C12 准备 | 真实 harness 订阅消费、凭据迁移、正式中心部署/运行、配对、实验、安装包发布和本机升级；不跳过阶段出口 |
| 2026-11-02 | Owner 最新：不要定时任务，由 Dot 监控；新增 PR 意见发用户并由云端 Agent 修复；额度低于 10% 暂停 | 覆盖旧定时要求；同一云端上下文继续原 PR 修复补测，保留固定 head 门禁 | 不创建额外定时或常驻监控；额度未知不估算，真实运行范围不扩大 |
| 2026-11-02 | Owner 澄清只做底座、上层以后再做；同意先指定一家执行与统一记录，授权修正同一计划后继续施工 | R2026-11-02.4；C01–C08 离线纵向实施及逐片自测/PR/双审/门禁合并，C09–C12 仅准备 | 跨厂商接力、自动选优/额度切换、复杂父子编排、竞赛与上层应用均后置；不扩大 live/部署授权 |
| 2026-11-02 | Owner 强调上下文跟任务走，并明确希望吸收 DeepSeek Super-agent 架构；多 Agent 自驱动提问只用于澄清 | 复核官方固定源码；将任务/派工分离、前后台分离、事件推进、持久上下文映射到现有 C02–C07 | 不授权每 Agent 无限循环、自动最佳厂商路由、DSH 专属业务工具或真实订阅调用 |
| 2026-11-02 | Owner 最新：把多 Agent 协作/DeepSeek 自驱动能力后置，先做好多 harness 聚合 | R2026-11-02.5 / R101；显式原生执行、统一任务记录与必要原生控制；调研保留 | 首期不做自主 Wake 派工、总管、协作策略、自动拆解或跨 harness 接力；不停止已授权聚合开发 |
| 2026-11-02 | Owner 在明确门禁说明后回复“过了就合并” | 重新核验准确 head、全部 CI、代码与安全明确结论后，依赖顺序合并 #29/#30；已执行并核实 | 不授权未验证的产品代码发布、部署或降低门禁 |
| 2026-11-02 | Owner 要求学习 T3/Multica，并接受 Claude 绕过权限询问；父级限定本轮本地文档准备 | R102–R104：公共契约、薄协议适配、逐 provider 证据与可选可见的 Claude 原生模式设计 | 不推送/提 PR/合并，不调用 Claude，不把工具审批跳过扩成取消提问、全局权限或未来高风险操作授权；C08 不换成 Claude |
| 2026-11-02 | Owner 要求多给架构图、明确目标并推进能推进的开发；父级继续本会话施工 | 恢复 C01–C08 中独立可离线验证的聚合产品切片，逐片源码/夹具/回归/质量和本地保存；远期助理方向留作上层 | 不因全仓 blocked 停止所有独立工作，也不越过全仓门禁发布；不扩大真实 harness、部署或应用层实施范围 |
| 2026-11-04 | Owner 明确“不用在意剩余额度”，继续同模型施工，并要求经常同步 GitHub、用小 draft/正式审查推进 | 覆盖旧 10% 暂停线及临时 local-only/no-PR；C01–C08 离线小片，受影响+质量通过可 draft，准确 head 全部 CI/两审明确后按依赖合并；父会话处理线上同步 | 不换 model/effort、不充值或迁凭据；C09–C12 仅准备；无真实 harness、正式中心、部署/发包、dispatch 或定时，不降低合并门禁 |

历史 Phase A/B 只覆盖原有范围。新任务实施授权到达后，在此新增日期、任务 ID 和准确范围。
无需重复确认已明确授权的同一范围；不能把范围外动作并入旧授权。

## 批次记录

### C00 — 2026-11-02 需求与规划基线

- 状态：完成（规划文档交付，非产品功能完成）。
- 输入 HEAD：`9de987f303e77a624adeb9b3feaceb2bb12c41ce`；初始工作区干净。
- 工作：固化 R01–R90；审计会话、能力、权限、执行、持久化；编排 C01–C18 和验证矩阵。
- T3 来源：本地 0.1.6 / `2359643cffa6`，摘要和文件 hash 见 AUDIT。
- DeepSeek 原型：来源版本未确认；不将已安装 App 视为同一原型。
- 改动：仅规划和文档入口，不改产品运行代码或数据库，不执行真实 harness。
- 输出候选：未提交；后续提交时补完整 SHA/PR，不以输入 HEAD 代替输出版本。
- 验证：90 条编号连续且完整；19 个任务行（含 C00）唯一，R01–R90 全部有覆盖映射；本地文档链接有效。
- Git 检查：ROADMAP 与 planning 文件未被忽略；`git diff --check` 通过。
- 质量：`make quality` 退出 0，报告 197 条 advisory risk signals；这些提示不代表新功能验收。
- 验证边界：未运行运行时代码回归、真实 harness 或跨平台测试；本次没有相应代码变更。
- 下一步：云端取得这些跟踪文件后做 C01；功能实施范围待 Owner 指定。

## 决策日志

| ID / 日期 | 决策与理由 | 影响 |
| --- | --- | --- |
| ADR-001 / 2026-11-02 | 采用 Owner 的基础设施定位；旧开发专用门禁保留在应用层 | R01–R08、R50、R72、R77；C02、C16 |
| ADR-002 / 2026-11-02 | 原生多轮交互和事件闭环优先，完整实例路由其次，对外契约稳定与业务分离最后 | R79–R83；任务依赖图 |
| ADR-003 / 2026-11-02 | 允许实现必要双向消息/请求送达，取代旧禁止 runtime mailbox 对这些需求的阻碍 | R21–R26、R35、R43–R59；不引入通用邮件/业务邮箱 |
| ADR-004 / 2026-11-02 | Git、候选、审查与发布不能成为普通任务必要条件；采用增量新路径和旧路径兼容 | R41、R50、R72、R77、R86 |
| ADR-005 / 2026-11-02 | T3 是行为与接口参考，暂不绑定服务；Center–Runner 权威结构保持 | R60、R88；不照搬默认共享工作区 |
| ADR-006 / 2026-11-02 | 路线图放根目录，细节放 Git 可跟踪 planning/，随任务持续更新 | 云端无需私人 docs/ 或本机文件 |

首批 harness、正式 API 路由和具体字段是设计建议，不在本表伪装为 Owner 已逐项批准。

## 待决事项与阻断

| 项目 | 当前事实 | 影响 / 继续方式 |
| --- | --- | --- |
| 新方向实施授权 | 原批 C01–C08 离线范围保留；本轮专项仅本地规划核查 | 本轮不发布；C09–C12 只准备，真实调用/部署不在范围 |
| 云端 HEAD 和环境 | 文档分支基于 main efa1ec1；C07 原检查点 be707b7 保留；专用环境仍 restricted / enforced | 不将工作区同步、配置声明或规划合并当作产品验证；当前受阻下载不重试 |
| 首批 harness 官方接口/订阅适用性 | Codex CLI 0.163.0 与 Antigravity ACP 1.4.5 离线基线固定，认证/真实能力未测 | 版本/schema/源码与真实调用分级；C08 仍优先 Antigravity，Claude 仅准备 |
| DeepSeek 原型版本 | 已确认 6337fc823ce20251c8de8085948165c81aaa701e | 静态审计完成；运行兼容和故障行为仍未测试 |
| 两种 harness 的真实验证 | 全部待测 | 不能据 mock/注册表宣布支持；按 VALIDATION 记录 |
| 全仓 Go 验证 | modernc.org/sqlite@v1.60.1 的官方下载重定向 storage.googleapis.com 后 Forbidden | 网络策略未生效变更；产品全仓 build/check/test 未通过，受影响夹具通过不能替代 |

以后每完成一个切片使用 VALIDATION 的模板追加记录，并更新主表、设计差异和验证证据。
长期维护表示相关工作交接时更新同一账本；未安排后台轮询、自动开发或定时通知。

## 后续规划修订 — 任务驱动 / R2026-11-02.2

- Owner 补充“任务驱动而不是用户对话驱动”，并提供 DeepSeek 原型的确切仓库。
- 新增 R91，保留 R01–R90；Task 是调度中心，Session 是资源，对话只是入口。
- 固定审计 DeepSeek 提交 `6337fc823ce20251c8de8085948165c81aaa701e`；采用建议见 TASK_DRIVEN 的 DS01–DS07。
- 解除“原型来源未知”缺口；不整包引入 DSH/Cordis，不借用其单仓库和隐式续工授权语义。
- 更新 C02 等现有任务的细节与 V16 验收，不改变前三阶段优先级，也不标记 C01 功能实施完成。
- 本次仍是资料分析和文档维护授权；未授权安装原型、调用模型或启动功能开发。
- 输出为未提交的文档更新；91 条需求及其覆盖映射、16 组验收场景、本地链接与 `git diff --check` 均通过。
- 本轮 `make quality` 退出 0，仍报告 197 条维护提示；未运行产品功能测试或真实 harness。

| ID / 日期 | 决策与理由 | 影响 |
| --- | --- | --- |
| ADR-007 / 2026-11-02 | Owner 明确任务驱动；任务生命周期与用户聊天、原生会话解耦 | R91、C02、C03、C05、C12、C13、C15、C17、V16 |
| ADR-008 / 2026-11-02 | DeepSeek 以固定源码做设计参考；整包/侧车集成仅为未来待评估方案，不是当前依赖决定 | R89、DS01–DS07；未增加运行权限 |

## 设计讨论 — 需求池 / 审查池 / 任务池 / 阻断池

- Owner 倾向只保留任务池和阻断池，并询问是否全部放入上层；本次记录为待决定建议，不代替最终选择。
- 建议：需求及业务审查归上层；底座保留任务调度、原生请求、等待和恢复事实，池作为投影。
- 已补 POOL_BOUNDARIES，明确一任务多原因、自动等待与人工处理分开、业务 hold 的权限边界。
- 重新查看固定 DeepSeek 版本的领域文档与 stage.ts，采用事实推导视图，避免照搬开发审查分类。
- 没有新增正式需求编号，也没有删除产品代码、页面、数据或门禁。
- 本次验证：规划链接与 `git diff --check` 通过；正式需求仍为 91 条；`make quality` 退出 0，报告 197 条维护提示。


## 已确认修订 — 任务与待处理 / R2026-11-02.3

- Owner 确认上一轮边界方案，选择“待处理”名称，并授权更新任务表；此前待决建议现已确定。
- 新增 R92：需求池/业务审查池归上层；任务调度和运行事实留在底座，以任务与待处理视图呈现。
- 待处理从来源事实推导，区分自动等待与需要介入；操作重验来源版本和权限，不建立重复 Blocker 状态机。
- 已更新 C02、C06、C11–C18 的交付/验收引用；C13 的任务/依赖事实保持原职责并纳入 V17。
- 新增 V17 分层验收，同步设计、视图边界、云端阅读入口及需求版本；保留原任务 ID 和历史批次证据。
- C00 为规划完成；C01–C18 仍为规划中。本次未改运行代码、页面、数据库或现有门禁，未调用真实 harness。
- 本轮验证：92 条需求及覆盖映射、19 个任务 ID/依赖/状态、17 组验收编号和本地文件链接均通过；`git diff --check` 通过。
- `make quality` 退出 0，报告 197 条维护提示；未运行产品功能测试。文件尚未提交或推送。

| ID / 日期 | 决策与理由 | 影响 |
| --- | --- | --- |
| ADR-009 / 2026-11-02 | Owner 确认“任务＋待处理”；需求/审查归应用，待处理为运行事实投影；无需另建通用阻断状态机 | R92、C02、C06、C11–C17、V17；保留旧开发门禁与证据 |

## C01 — 2026-11-02 只读复核与首个切片准备

- 状态：只读子阶段已交接；C01 整体仍为规划中，版本兼容、首批实例及真实验证未完成。
- 范围：Owner 本轮明确只读源码复核与方案准备；Antigravity 进入接入计划，不等于已实施支持。
- 本地输入：`9de987f303e77a624adeb9b3feaceb2bb12c41ce`，分支 `codex/review-protocol-recovery`。
  Owner 已有 4 个 tracked 文档修改，ROADMAP/planning 未跟踪；均保留，无 checkout/reset/fetch。
- GitHub main：`43f208327372fda8db94babda41e4a7d38a0e8dc`；与本地 tree 等价的 #28 head 比较有 42 个差异文件。
  本地缺 #27；补读 coordination 的记录/鉴权/游标路径，不声称完整复核全部最新主线。
- 输出：[C01_REVIEW](C01_REVIEW.md) 保存精确基线、源码入口、S/D/G 证据和 C02–C08 模块/接口/依赖/验收。
  复用现有事务、身份围栏、spool 和保守恢复；新 Task 无 Git/聊天前置，旧开发门禁保持。
- 适配建议：C07 优先 Codex app-server；C08 核验一个 ACP 实例，优先核验 Antigravity 官方服务端，dsh 保留候选。
  Antigravity 桌面 2.28.2 静态确认，常用 CLI/ACP 路径未找到；版本对应、认证和能力未实测。
  未读取凭据或调用私有桌面 RPC；没有开启 harness、模型、后台运行或实验。
- 接口资料日期：2026-11-02；当前官方文档与安装版本严格分开，源码/声明不标为 F/L。
- 方案次序：C02 固定最小契约，C03/C04 可独立推进，C05/C06 集成竞态，C07 后 C08 真实验证；
  稳定公共 API、完整路由及开发应用迁移仍归 C09–C18，不在这轮提前实施。
- 输出候选：文档工作区未提交/未推送；本轮没有产品运行代码或数据迁移。
- 验证：92 条需求及覆盖、19 个任务及前向无环依赖、17 组验收编号、81 个本地文件链接和文档空白检查通过；
  `git diff --check` 通过。`make quality` 退出 0，仍报告 197 条维护提示；比较基线是本地 origin/main，
  不是最新远端 main，不能用该结果声称最新主线已验证。
- 只读独立复核修正 3 类表述：目录探测复用身份而非长连接；基本围栏仍待实现；
  WakeIntent 可继续现有 Run/Turn，不能每次唤醒都创建新 Run。没有功能或真实 harness 通过结论。
- 本地辅助证据：`.coordica-acceptance/runtime/c01-20261102/` 保存文档检查摘要和质量日志；
  本文件与 C01_REVIEW 已包含交接所需事实，云端不依赖该忽略目录。
- 下一步：保留规划，完成固定基线和协议版本核验；收到切片实施授权后再进入 C02，不以方案自动启动。

## 云端实施批次 — 2026-11-02 准备与派发

- Owner 已追加云端实施和 PR 闭环授权；准确范围见上表及 [CLOUD_EXECUTION](CLOUD_EXECUTION.md)。
- 准备：C01–C08 聚焦 PR 包，C04/C06 可再按事件/效果、请求/投影拆分；C09–C12 先细化后续工作。
  C02 后 C03/C04 在稳定接口上可并行，共享迁移和最终集成串行；不双派工、不提前放宽阶段验收。
- 模型固定 `gpt-6.1-sol` / `ultra`；工具必须确认实际目标支持，不静默回退。
- 当前环境核对：已保存的可运行配置只有 poi-platform、trade-agent，没有 Coordica；未复用无关项目环境。
  原生工具支持列出/启动配置，未提供创建/修改环境接口。Codex App UI 访问被限制，网页版/Edge 操作超时；
  已请求 Owner 在原生界面发布绑定 `5intro/Coordica` 的专用环境，待其可用后继续派发。
- 本地工作区保留原状；先准备只含公开规划/规则的分支，基于最新远端 main，不上传私人 docs、日志或数据。
- 云端 environment/thread/host：尚未取得；不把准备任务或创建请求算作已运行。
- 规划分支：`codex/task-runtime-cloud-batch-20261102`；已基于远端 main 原子提交并创建
  [PR #29](https://github.com/5intro/Coordica/pull/29)，初始 head `27ca7f49ea58436bac6bc86d1a95afd76b9b1d33`。
  仅 14 个 Markdown 文件，README 保留远端 #27 增量；未修改本地 Git 元数据或上传私人资料。
- 初始 head 审查：已发布代码评论 6573752140、安全评论 6573752607；机器人在本轮触发之后分别明确报告无重大问题/无安全问题。
  安全汇总的 null 不作为通过依据，采用绑定该 head 的明确无发现回执。
- 初始 head 的三平台 CI 在打包 README 链接回归失败：新相对 ROADMAP 链接不在发行包内。
  已将该链接改为仓库页面；本地 `python3 -m unittest discover -s scripts -p test_package_release.py` 的 11 项回归通过，
  `git diff --check` 通过。更新后 head 的 CI 和两项审查须重新确认，旧通过不继承。
- 文档检查：92 需求、19 个任务/依赖、17 组验收、91 本地文件链接/空白检查通过；
  `make quality` 退出 0，197 条既有提示，本地比较基线与最新远端不同，不代替后者验证。
- 定时监控：创建被工具拒绝，返回“requires approval, but approval policy is never”；没有创建成功、没有监控 ID。
  不绕过审批直接写 scheduler 文件或另起 cron。本批监控若后续获准创建，不因第一个规划 PR 合并就结束。
- Owner 补充创建环境也连接失败，要求重试浏览器扩展；扩展可以连接并打开 Codex 页面，但进入 Cloud 仍超时。
  已请求错误原文和发生阶段；尚无环境发布/云端派发成功证据。
- 正式中心运行配置未改；没有配对、部署、模型测试或重新启动赛车实验。
- 原 PR 已更新到 `619061a5bacd48f7eda0801783587ea1d5cbb8af`；最新代码/安全触发评论为 6573926816 / 6573927206。
  本次最后观测：该 head 的三平台 push/PR 检查均运行中，两项审查也运行中；未合并，旧 head 的通过不继承。
- 本批尚无云端会话、已发布 Coordica 环境或成功创建的定时监控；不能承诺离开本轮后仍自动跟进。
  下一步先取得 Cloud 失败原文/阶段并恢复环境创建，以及解决工具的自动化审批限制，再实际派发和登记监控。

### 同日重试：环境创建与监控权限恢复

- Owner 要求再次创建 Coordica 云端环境；未扩大真实 harness 或正式中心运行范围。
- 重新完整读取环境配置，仍只有 poi-platform、trade-agent；没有绑定本仓库的 runnable 配置，未占用其他项目环境。
- 原生浏览器扩展可列出标签页，但读取旧 Cloud 入口返回 `Debugger unattached`；新建标签页后使用 AX 读取仍超时。
  另试应用内浏览器连接也超时。未获得新建/发布页面，无法确认环境创建；未使用私有 API 或绕过浏览器安全机制。
- 当前审批权限已恢复。通过原生 automation_update 成功创建本批 heartbeat：`coordica-pr`，ACTIVE，每 20 分钟。
  工具返回创建成功，并已通过 view 显示确认；前述“没有监控”的状态已被本次事实取代。
- 监控沿用本批原授权和固定门禁；环境发布后才用 `gpt-6.1-sol` / `ultra` 派发。
  保持至本批全部应提交 PR 合并且无遗留应提交工作，不因仅 #29 合并而删除；不宣称本地工具在关机后仍可用。
- PR #29 最新 head 仍为 `619061a5bacd48f7eda0801783587ea1d5cbb8af`。两项审查有绑定此 head 的明确无发现回执，
  未解决 inline threads 为 0；最新观测已有 Linux/macOS job 成功，但 Windows 及部分重复触发 job 仍运行，未合并。
- 环境和云端会话仍未创建成功；任务准备不等于已派发。正式中心、实验、配对和部署均未改变。

### Owner 纠正：定时续工归施工 Agent

- Owner 明确要求正在施工的 Agent 自己定时跟进审查并继续施工，不接受派发者/本对话的全局监控替代。
- 已通过原生 automation_update 删除错误绑定当前本地对话的 `coordica-pr`，工具确认 `deleteStatus=deleted`。
  这是 Owner 对监控方式的纠正，覆盖此前“保留至 merge”的这一个错误监控，不是把未合并工作标成完成。
- 已更新 CLOUD_EXECUTION：环境和施工会话创建后，由施工 Agent 在自身会话建立定时续工并核验绑定，
  沿用自测、PR、两项审查、修复和固定 head 门禁全过后合并；只在自身负责 PR 全部合并且无遗留工作时删除。
- 目前环境/施工会话仍不存在，因此没有创建替代监控。目的环境不支持云端定时唤醒时报告阻断，
  不改成本地 heartbeat、全局任务或常驻 sleep 轮询。正式中心与实验状态不变。

## C01 — 云端环境接收与离线协议固定（2026-11-02 UTC）

- 本节覆盖上文“环境/会话未创建”和旧定时安排的当前状态；历史记录保留，不当作当前事实。
- 父会话提供原生创建与页面证据：10:23 UTC 以 `model=gpt-6.1-sol`、`thinking=ultra` 创建并 started；
  thread `01a19bc9-6259-7731-91a0-6742b1bf8031`。10:24:36 UTC 原生页面选择器显示 `GPT-6.1 Sol Ultra`。
  容器无实际模型字段，初次据此等待；收到父级产品页面证据后解除等待，没有改模型或启动嵌套 Agent。
- 环境：父级 10:22:55 UTC catalog 证据为 `Coordica Cloud`，仅绑定 `5intro/Coordica` / main。
  运行时确认 provider=cloud、running/connected、observations_current=true、网络策略 enforced，未配置 secrets/身份。
  配置版本 `343491389455eaeb744fe7e39841a83014c1cfceb2e6d27b4f6b764d7366b976~cecfgver_6ae863cb84d481a09bd37680ccf79957` 与父级证据相符。
  工作区 `/workspace/Coordica` 的 origin 为目标仓库；未迁移本机凭据、数据或生产配置。
- 远端实采 main `43f208327372fda8db94babda41e4a7d38a0e8dc`；规划 #29 head
  `6325566dde16e80e079c5cb03e673f39aeff5992`，open/未合并，14 个 Markdown 文件。
  从该 head 接收完整基线 R2026-11-02.3，工作分支 `codex/task-runtime-c01-20261102`，tracked 初始干净。
- 已完整读取必读规划和仓库规则；相关最新源码复核、精确工具/协议版本、归档与 schema 摘要见
  [C01 云端固定基线](C01_REVIEW.md#6-云端接收与固定离线协议基线2026-11-02-utc)。
- 工具实测：Go 1.27.2 linux/amd64（官方归档校验后安装 `.tools/go`，gofmt 可用）、Node 24.19.0、Python 3.12.14、Git 2.52.0。
  系统 `/usr/bin/go` 不是本次使用的编译器；安装文件在忽略目录，不提交工具链。
- 固定首批离线目标：Codex app-server / 实测 CLI 0.163.0，以及 Antigravity ACP / 注册表 1.4.5。
  Codex 仅本地版本/schema 生成，Antigravity 未安装；均未认证探测、调用模型或执行真实工具。
  ACP v0.11.0 stable schema 和 Antigravity 注册表固定 commit/摘要；不静默选 dsh。
- `make quality` 在最新 main 比较基线上退出 0，输出 `maintainability-v2-advisory: no new risk signals`。
  这是文档切片和离线接口证据，不是产品多轮/审批通过；本轮没有改产品代码或迁移数据库。
- #29 当前 head 的代码/安全回执均由 `chatgpt-codex-connector[bot]` 明确无发现，分别为
  [代码 6574348981](https://github.com/5intro/Coordica/pull/29#issuecomment-6574348981)、
  [安全 6574384202](https://github.com/5intro/Coordica/pull/29#issuecomment-6574384202)，关联 `6325566dde`。
  10:25 UTC CI run `41425416974` 的 Ubuntu/macOS success，Windows in_progress，review threads=0；未合并。
  没有新增待修复意见；最终合并仍须重核当前 head 和所有检查实例。
- 当前监控归 Dot；本施工会话没有创建任何定时任务或额外监控。额度当前未知；收到可验证低于 10% 信号即安全暂停。
- C01 状态为待验证（离线基线已固定，真实实例/认证未测）。下一步提交本切片、触发双审并按新 head 核验；
  C02 的独立中立 task/input/wake 用例与 scoped identity/instance 可在本批继续准备，真实阶段出口不提前通过。

## 暂停后恢复 — R2026-11-02.4 的底座范围与最小架构

- 暂停收口时 branch 为 `codex/task-runtime-c01-20261102`，本地/远端均为
  `871c14db98cddcf2fa5a6222a3459e41f810eab5`，工作区干净，没有遗留测试/构建进程。
  仅推送四个文档修改；创建 C01 draft PR 被自动审批拒绝，理由是未识别开独立 PR 的明确授权，未创建、未绕过。
- Owner 此后明确同意修正同一计划并继续施工；父级重新明确逐片自测、draft PR、双审和固定 head 门禁。
  只依据新增授权证据重试先前被拒动作一次；仍拒绝则停止该动作并报告，不换工具。
- 父级原生会话继续指定 `gpt-6.1-sol / ultra`，同一环境版本 running/connected，网络 enforced；
  11:14 UTC 父级实读共享周额度剩余 45%，未触发低于 10% 暂停线；没有充值、重置或创建定时。
- 再核远端 main `43f208327372fda8db94babda41e4a7d38a0e8dc`、#29 head
  `6325566dde16e80e079c5cb03e673f39aeff5992` 均未变化，#29 仍 open。
  此次读得该 head 两次 CI 的三平台共六个 check run 全部 completed/success；两项明确无发现回执仍绑定该 head，inline threads=0。
- 新基线保留旧 92 条，追加 R93–R100：只做多 harness 底座；Task 持有上下文；调用方指定实例；
  Codex 最小纵向先行、控制原语随需集成、第二家验证；上层应用/跨厂商交接/复杂编排/自动选优后置。
  C15 基本接口不依赖完整 C13/C14，C18 底座出口不依赖 C16 应用迁移或 C17 完整界面。
- DeepSeek 证据：完整核读固定 `6337fc823ce20251c8de8085948165c81aaa701e` 的 000/001/007 文档，
  复核 core ports/intake/assignments、app runtime/effects 全文及 engine/tickets/executor/background 相关方法。
  原型未安装或运行；机制映射与已有/缺口、适用 C 任务和 V19 见 TASK_DRIVEN，不复制 DSH 专属工具和业务平台。
- 先完成本次文档验证与 PR；第一代码切片为 C07 最小离线原生端口，随后 C02 的持久任务上下文和输入。
  C03–C06 仍保留必要生命周期、事件、补充/中断、原生请求与可靠性；不先建全通用状态平台。
- 本次文档检查：100 条连续需求、19 个 C 任务、19 组 V 场景、75 个本地文件链接均通过；
  `git diff --check`、`make quality` 退出 0，后者报告 no new risk signals。没有把文档检查当作功能验证。
- #29 合并动作被自动审批拒绝：审查器认为当前授权只覆盖 review handling/fixes、未授权 merging，
  未识别父级传入的原有门禁合并授权。已知未执行，#29 仍 open；不绕过或重复合并，交父级处理授权证据。
- 已将 R2026-11-02.4 修订推送为 `8044a2b0ade9f71e091e4396418759a67bde556a`。
  依据本次新增授权证据重试 C01 draft PR 一次，自动审批仍拒绝，认为没有覆盖 separate draft PR 的新授权；已知未执行。
  没有创建 PR、触发审查或重试 merge；不通过其他工具绕过。代码可本地准备，外部 PR/合并动作分别保持 denied。
- Owner 后续关注多 Agent 协作：已明确每次 Run/Assignment 指定目标而非整个 Task 绑定单 Agent；
  同 Task 可计划多个显式执行者，独立 Session/输出、结果按 Run/代际回写和上下文 CAS，依赖由调用方明确推进。
  这些新接口仍是待实现计划，不据旧开发调度或原型源码宣称已支持；高级自动编排没有加入本批。

## C07 — 最小 Codex app-server 离线传输切片（本地检查点）

- 输入：C01 文档 head `0f8da8055605550145fcbe6bc005e7ce383c5c46`，R2026-11-02.4。
  产品代码位于独立分支 `codex/runtime-codex-peer-20261102`；不修改待审批的 C01 分支或 PR 目的地。
- 实现：`internal/agent/appserver` 为第一原生端口，显式绝对可执行文件/工作区/环境；
  仅 initialize/initialized 握手，保留原生启动信息，不自动登录、选模型、创建 thread 或启动 turn。
  显式 RPC 请求与乱序响应关联；结构化通知和原生提问/审批回调分开，连接身份/原文指纹拒绝旧回调和重复答复。
  答复只报告本地 queued，不伪造原生消费 ACK；请求超时或断连后结果 unknown，不自动重放。
  有界帧/调用/事件/原生 ID，慢消费者及协议故障明确失败并停止监督进程；保留实际 TreeStopped。
- 这只是适配层传输，不是完整 C07 或 C02–C06：尚无新 TaskContext 持久化、身份授权、绑定/Turn 代际、
  持久事件/请求对账或公共 runtime 入口；没有接到生产 Runner，旧 exec 驱动及开发门禁未改。
  封装协议差异但保留身份/进度/产物/审批/失败可观察性；完整 UI 不在本批。
- 离线证据：监督夹具子进程完成同连接两轮、resume 不重发、steer/interrupt 原生目标、
  数字/字符串请求 ID、跨连接/重复/改内容回调拒绝、乱序响应、无效握手/JSON/UTF-8、
  超时/丢响应/超大帧/慢消费者；没有调用安装的真实 Codex、任何模型/账号或上层业务。
- 回归：关闭 live opt-in，使用仓库 `scripts/test-go.py` 执行
  `-race -count=1 -timeout=3m ./internal/agent/appserver ./internal/agent ./internal/process`，退出 0；
  输出分别为 1.285s / 16.735s / 14.174s，监督器确认 owned processes stopped、temporary root removed。
  相同三包的 `go vet` 无错误，前端 `npm run typecheck` 通过。
  `make quality` 退出 0，有一项新 advisory：测试夹具 fakeServer 131 行；它是单个受控协议模拟器，未扩张生产职责。
- 构建：`make build check quality` 尝试先构建；前端 npm ci/build 成功（既有 bundle size 提示），
  Go 主程序构建因 `modernc.org/sqlite@v1.60.1` 下载被阻断，退出 2。
  官方 proxy.golang.org 重定向到 storage.googleapis.com 后返回 Forbidden；当前 enforced 允许列表不含该目标。
  未换非官方镜像、绕过代理或扩网络。全仓 build/check/test 依赖此项，保持未通过；不重复已知被拒的下载。
- 首次直跑 Go 测试和 npm 安装分别遇到默认 home 缓存只读，已将 GOCACHE/GOMODCACHE/GOPATH/npm cache 定向到工作区；
  这是运行环境修正，不修改产品或声称原失败通过。临时日志只在受控工作区/临时目录，不提交原始依赖 URL 查询参数。
- 发布/审查：本切片仅本地保存，未 push、未建产品 PR、未触发审查或合并。
  C01 创建 draft PR 的第二次拒绝和 #29 merge 拒绝仍保持 denied，由 Dot 请求准确动作授权；本会话没有重试。
  最近只读 #29 仍 open，故待确认 C01 base 仍为 `codex/task-runtime-cloud-batch-20261102`，没有默默改成 main。
- 下一步：先由父级处理明确 PR/merge 授权及官方 Go 依赖下载的网络配置；全仓门禁未过不能声称可合并。
  在同一纵向切片上继续 C02 的任务上下文/输入及显式 Run 绑定，而非铺完整通用状态平台。

### 同日更新：精准授权后 C01 PR 已创建

- Owner 对指定仓库/head/base、仅含文档的 C01 draft PR 请求直接回复“允许”；此次新证据只用于该动作，未扩大到 #29 merge。
- 创建前重新只读核对：C01 远端 head 仍 `0f8da8055605550145fcbe6bc005e7ce383c5c46`，
  base 分支仍 `6325566dde16e80e079c5cb03e673f39aeff5992`，#29 open/未合入，没有既存同分支 PR。
- 11:54:28 UTC 成功创建 [PR #30](https://github.com/5intro/Coordica/pull/30)，draft，base 为
  `codex/task-runtime-cloud-batch-20261102`，head 为上述 C01 SHA，9 个文档文件；没有混入本地产品代码。
  C01 分支未移动，本地 C07 源码保存为 `c106015b8d30b0805a2d5d3868a07d35f5ef00e2`，未推送。
- 明确触发[代码审查 6576496662](https://github.com/5intro/Coordica/pull/30#issuecomment-6576496662)
  和[安全审查 6576498142](https://github.com/5intro/Coordica/pull/30#issuecomment-6576498142)，作者均为 5intro。
- 11:55:58 UTC `chatgpt-codex-connector[bot]` 在[代码回执 6576519278](https://github.com/5intro/Coordica/pull/30#issuecomment-6576519278)
  对 `0f8da80556` 明确表示未发现重大问题。没有新增待修复代码意见；安全审查仍 running，null 不当作通过。
  该完整 head 当前有六个 CI check run：早一次 Ubuntu/macOS success、Windows running，另一次三平台均 running。
  尚无全门禁通过结论；#29 merge 没有重试，仍单独保持 denied。
- 测试收口只读核查发现 4 个 process.test 条目为 Z 状态、PPID=1，均已退出且不再执行，待环境 PID1 回收；
  没有仍在运行的本会话构建/测试进程。未杀其他进程或修改系统回收行为。

## 最新首期优先级 — R2026-11-02.5

- Owner 再次收紧：把刚讨论的多 Agent 协作/DeepSeek 自驱动能力放到后面，先做好多 harness 聚合。
  保留 R01–R100 历史，追加 R101；同一 ROADMAP、需求/设计/验证/执行文档同步，不另建规划。
- 首期只做明确选择原生 harness/实例执行、统一 Task/Thread/native Session/机器/工作区、进度与产物记录，
  以及必要输入/中断/原生审批/恢复/安全幂等。任务上下文归 Task，仍不要求 Git 或业务审查。
  协作接口、自主 Wake 派工、总管、自动拆解、复杂父子任务及跨 harness 接力均后置。
  V19 首期仅取任务上下文/版本/来源、单次 Run 归属、重复/迟到输入与回调围栏，其他研究场景不阻塞首期。
- 精准创建许可已成功落实为 [C01 draft PR #30](https://github.com/5intro/Coordica/pull/30)，
  head `0f8da8055605550145fcbe6bc005e7ce383c5c46`，base 仍为 `codex/task-runtime-cloud-batch-20261102`。
  该旧 head 的[代码审查](https://github.com/5intro/Coordica/pull/30#issuecomment-6576519278)与
  [安全审查](https://github.com/5intro/Coordica/pull/30#issuecomment-6576545331)均由 `chatgpt-codex-connector[bot]` 明确无发现。
  本轮更新原文档 PR 后必须重新核新 head CI/双审，不能继承上述旧结果；没有新增待修复意见。
- 产品代码在另一本地分支 `codex/runtime-codex-peer-20261102`，检查点
  `5d330a2372a3a226cef5e72e5d4911be7f114ba8`（代码提交 `c106015b8d30b0805a2d5d3868a07d35f5ef00e2`）。
  新包、既有 agent/process 的 race 回归通过；无自主 Wake 或协作代码，不混入 C01 文档 PR。
- #29 仍 open；合并的自动审批拒绝未被本次 PR 创建许可覆盖，没有重试，也不默默更换 #30 的 base。
  全仓 Go 构建仍因官方模块下载跳转的 storage.googleapis.com 不在 enforced 允许列表而 blocked；没有绕过。
  不创建定时，真实订阅 harness 未调用，低于 10% 的可验证额度信号仍立即安全暂停。

### 首期范围更新与下载拒绝事实

- C01 原 PR #30 已更新为 `bf098f88db5b8128b9d29b4bdb3d5ce7b566a64b`，仍是原规划 base、9 个文档。
  明确重新触发[代码审查 6576657989](https://github.com/5intro/Coordica/pull/30#issuecomment-6576657989)与
  [安全审查 6576659241](https://github.com/5intro/Coordica/pull/30#issuecomment-6576659241)；没有在其 running 时重复触发。
  旧 `0f8da80` 的双审和 CI 不继承。父级 12:04:55–12:05:23 UTC 观察该新 head 双审及六个 CI 均运行中，无可行动意见。
- 本地代码分支合入上述文档优先级；PROGRESS 的两个追加记录保留后串行解决冲突，无代码或历史丢弃。
  下一代码工作仍只做 Codex/ACP 薄适配的共同传输与控制验证，不接自主调度、Wake 或协作策略。
- 下载原始错误（仅将签名 URL 的查询参数省略）：
  `modernc.org/sqlite@v1.60.1: Get "https://storage.googleapis.com/proxy-golang-org-prod/4637baafbecfb238-modernc.org:sqlite-v1.60.1.zip?[query redacted]": Forbidden`。
  随后 `make: *** [Makefile:9: build] Error 1`，整次 make 命令退出 2。
- 当前 `/etc/codex/network-policy.json` version=1、restricted，egress_rules 的键只有 host，缺 storage.googleapis.com；
  运行时状态确认策略 enforced。该域在当前配置下未获允许，是硬网络边界；仅凭 Go 的 Forbidden 不能区分具体 403 产生层。
  这不是命令审批器的 approval rejection，也没有已获准的临时网络例外。
- 可供用户确认的最小配置请求：仅增加 HTTPS `storage.googleapis.com`，用于官方 Go 模块 ZIP 分发，
  保持现有代理/CA、其余 allowlist 与权限不变。现有观察到的策略粒度是 host，不能声称只授权上述单个 ZIP 路径。
  本会话只有 environment_status/diagnostics/read_environment_diagnostic 读取工具，没有配置变更工具；
  须经受支持环境配置流程及用户确认，能否热应用未验证。未修改网络、试其他域/代理/缓存或重新发送被拒下载。
- 父级 12:03 UTC 实读共享周额度剩余 44%，未触发低于 10% 暂停线；没有重置或充值。

## #29/#30 合并与 main 回执（已完成动作）

- Owner 新的“过了就合并”授权到达后，重新核准精确 head、六项三平台 CI、明确代码/安全回执和未解决线程。
  [#29](https://github.com/5intro/Coordica/pull/29) 于 12:56:32 UTC 合并，merge
  `2f3e23b7d2ff88147ec23a10ec81c3e5484e530d`，候选 `6325566dde16e80e079c5cb03e673f39aeff5992`。
- #30 retarget main，head 始终为 `bf098f88db5b8128b9d29b4bdb3d5ce7b566a64b`，仍为 9 个文档，无产品代码。
  原 base 与新 main 的完整 tree 均为 `4d276456b291c44f26054cee395d454681074aeb`；
  两份 compare 的 9 文件/blob/增删/完整 patch 逐项相同。
  已独立核对[明确安全回执 6576698059](https://github.com/5intro/Coordica/pull/30#issuecomment-6576698059)
  覆盖该同一 head、同一内容；后轮 Completed/null 不用作通过。原生报告链接未能打开，不声称读到完整报告。
  最新[代码回执 6578016883](https://github.com/5intro/Coordica/pull/30#issuecomment-6578016883)明确无发现，
  作者与安全回执均为 chatgpt-codex-connector[bot]；六项 CI success，未解决线程 0。
  适用性证明已保存在[覆盖记录 6578267081](https://github.com/5intro/Coordica/pull/30#issuecomment-6578267081)，非自行批准 review。
- [#30](https://github.com/5intro/Coordica/pull/30) 于 13:24:23 UTC 合并，merge/main
  `efa1ec1f8191b5fd4530cde6678d5b2e05fc4b58`；完整树与已审候选一致，原分支保留。
  本轮再次只读核验两个 PR 均 merged，并确认该 main 的
  [run 41452700790](https://github.com/5intro/Coordica/actions/runs/41452700790) 三个平台 job 均 completed/success。
  以上只证明文档候选与 main CI，不是 C01–C08 产品或真实 harness 验收。

## 公共契约与 provider 规划准备 — R2026-11-02.6（仅本地）

- 输入：公开 main `efa1ec1f8191b5fd4530cde6678d5b2e05fc4b58`、R01–R101；新增 R102–R104，保留全部旧编号。
  分支 `codex/provider-contract-plan-20261102`，独立 worktree，保护 C07 原分支 `be707b7263bb98fa98c7a58fb660c084bdc206a5`。
- 规划：沿用同一 C 表/现有 V 场景；C02/C07 的窄公共控制契约、C08 通用 ACP 与 provider 配置分层，
  每家能力/版本/声明/fixture/真实证据独立。完整能力发现仍在 C09，不引入通用推理循环或自动调度。
  Claude 原生 bypassPermissions 记录为显式、可选、可见配置，提问回传独立；不禁用 AskUserQuestion。
- 来源：复核 T3 `47f2c8d29e981c7723467efe137ee19e91df924e` 的接入指南/公共契约及相关 ACP 实现，
  Multica `e8b6a97643ccc35efbcf2a4675c8d088a288ed6e` 的 Backend/Session 与 Codex/Claude/Kimi 相关实现；
  固定 LICENSE 与 Claude 官方文档证据见 AUDIT。没有复制第三方代码、安装依赖或运行参考产品。
- C07 历史离线证据仅作交接：此前 appserver/agent/process race 回归、scoped vet 和前端 typecheck 通过；
  最小传输尚未接生产 Runner，也没有 Task/权限/持久请求完整链。本轮未重跑产品测试，不将其列为新通过。
  全仓构建此前被 SQLite 模块下载阻断，本轮没有重试；当前实例策略仍不允许目标域。
- 父级 15:59 UTC 实读共享周额度剩余 44%，未触发低于 10% 暂停线；同一原生 Sol/Ultra 会话继续，未换模型。
  不创建定时/额外监控、不重置充值，不迁移凭据、不部署发包或启真实 harness；中心暂停、自动派发关闭。
- 文档验证：104 条连续需求、19 个唯一 C 任务、19 组 V 场景、全部需求责任映射、78 个本地链接与新增锚点通过；
  同时核对 C01 仍待验证、C02–C08 仍规划中、C08 保持 Antigravity 优先。`git diff --check` 通过。
  以 main `efa1ec1f8191b5fd4530cde6678d5b2e05fc4b58` 为固定 QUALITY_BASE，
  设置已有官方 Go 1.27.2 的 PATH、GOTOOLCHAIN=local、GOPROXY=off、GOSUMDB=off 后执行 `make quality`，退出 0，
  输出 `maintainability-v2-advisory: no new risk signals`；只执行本地文档/源码清单检查，没有下载依赖或测试产品能力。
  CLOUD_EXECUTION 的审查说明同步为实际门槛：明确结论必须覆盖当前 head/内容，null 不通过，不能声称读过不可读报告。
  未降低代码/安全双审或三平台 CI 要求；本轮没有 PR/合并动作。

| ID / 日期 | 决策与理由 | 影响 |
| --- | --- | --- |
| ADR-010 / 2026-11-02 | 公共消费方契约、薄协议适配、同协议复用与逐 provider 能力证据分层 | R102–R103；C01–C08、C09 准备、C15；V01、V03–V06、V14、V18 |
| ADR-011 / 2026-11-02 | Owner 接受 Claude 可选跳过工具审批；所选/生效模式可见，与原生提问及底座权限分开 | R104；后续 Claude 准备，C08 仍 Antigravity；不更改现有驱动或当前云端权限 |

## 恢复离线实施 — C07 原生目标与控制操作

- Owner 要求明确架构目标并推进可推进的开发。远期个人助理/项目与知识管理方向已明确，
  当前仍先做好多 harness 聚合；不因此实现助理业务、知识图谱、多 Agent 总管或全多节点体系。
  官方原生 harness/订阅路径优先，不提取凭据或做反代，也不承诺零封号风险。
- 独立产品分支从 C07 `be707b7263bb98fa98c7a58fb660c084bdc206a5` 建立，合入本地 R6 文档。
  合并命令首次误落在原工作区，只造成未提交的文档冲突；核准 HEAD/MERGE_HEAD 后撤销该次合并，原分支恢复干净。
  随后在独立工作区串行保留双方规划和历史，merge `3940f23`；没有 reset/rebase 或丢弃产品源码。
- 源码：appserver 增加 thread/turn 窄控制端口；明确 model/approval/sandbox 和原生生效配置，已知不符拒绝执行。
  Thread/Turn 目标为连接内不可变句柄；resume/read 不重放，steer 固定 expectedTurnId，interrupt 不暗建下一轮，
  RPC 成功不等于 Turn/后台停止。无 Git 目录与符号链接工作区可用；无效原生响应保留 unknown 并停止连接。
- 这不是 C02 的 Task/Run 持久化、跨进程绑定代际或完整 C03–C06。未接生产 Runner，旧 exec 未改，
  原生推理/工具仍归 harness；原生 options 支持范围只是当前 typed 子集，其他能力不伪装为已支持。
- 夹具：手写 schema-informed 受控子进程核对原生字段/目标和实际操作次数，覆盖两轮、恢复不重发、
  stale steer/interrupt、模型/工作区不符、错 ID/缺失结果、符号链接及无 Git 路径；不是原生录制或真实调用。
  关闭 live opt-in、GOPROXY=off/GOSUMDB=off，仓库监督脚本执行 appserver 包
  `-race -count=1 -timeout=3m`，退出 0，1.564s；owned processes stopped、temporary root removed。
- 下一独立切片：原生问题/工具审批的 typed 目标与答复校验，以及 resolved/Turn 结束后的回调失效。
  全仓依赖下载仍 blocked，不重试，不推送/建 PR/触发外部审查，真实 harness 全部待验证。

### C07 相邻切片 — 原生请求答复与连接内失效围栏

- 上一代码切片已保存为 `824db3e`；当前继续同一独立产品分支，原 C07 `be707b7` 和文档 `1189e10` 未改。
  父级 16:30 UTC 实读共享周额度 43%，未触发 10% 暂停线；架构图由父级完成，不在本片扩大应用层。
- 源码：Turn.Request 仅接受同一连接/thread/turn 的真实已登记回调，分问题/命令审批/文件审批；
  保留原生问题 ID、选项、secret/other/blocking 事实和原始参数的防御性副本。
  实验性问题须显式协商；答案集合精确对应原生问题；审批仅转发原生选项，缺列表时将固定 schema 基本值标为 schema_default。
  不自动批准、取消问题工具、扩权限或创建下一轮；答复仍只返回本地 queued，不能当作原生已消费。
- 失效：明确 serverRequest/resolved 在发布事件之前关闭对应回调，数字/字符串 ID 分开；
  未见原请求的 resolved 也保留有界 tombstone，阻止迟到 callback 复活。
  上层在结束/撤销执行授权时显式 InvalidateRequests；连接内 pending 和迟到回调都不再可答，目标 tombstone 上限 1024。
  原生 Turn 完成不证明后台工作已停，因此不单凭 turn/completed 关闭所有请求；修正上一段拟议的笼统失效条件。
- 声明边界：这是协议连接内保护，不是持久 PendingRequest、当前主体授权、跨重启代际或完整 C06。
  这些仍依赖 C02 持久任务/Run/实例/授权账本、C04 事务事件及效果；不以额外内存状态机替代 SQLite 事务。
  尚未接生产 Runner，没有新增公共 runtime API 或生成契约，因此本片不产生 API 生成漂移。
- 夹具：同一监督子进程核验问题/审批真实线协议字段与计数；覆盖相反/并发重复答复、错连接/目标、内容变化、
  非原生选项、schema 默认值、experimental 未开、未知方法、resolved 未消费、迟到回调、显式撤销、容量及中断无终态。
  另验证 Turn 完成不等于原生请求已解答或后台停止；仍为手写模拟帧，不是 native transcript 或真实 harness。
- 首次回归有两项失败：实际缺陷为 JSON null 被 Go string 解码为空值，已改为只接受原生字符串/对象决策，
  对象先做重复/null 校验并保留数字精度；测试故障为把 JSON 空白变化当内容篡改，已改为更改实际问题文本。
  补测 appserver race 退出 0（1.537s）；没有把原失败忽略或降低行为标准。
- 受影响回归：关闭 live opt-in、GOPROXY=off/GOSUMDB=off，通过仓库监督脚本执行
  `-race -count=1 -timeout=3m ./internal/agent/appserver ./internal/agent ./internal/process`，退出 0，
  分别 1.841s / 17.271s / 14.148s，owned processes stopped、temporary root removed。
  新补未观察到原请求的 resolved 场景后，appserver race 退出 0（1.528s）；
  增加不同问题答案及相反审批决策的并发唯一答复后再验，退出 0（1.536s）；两次监督清理均确认完成。
  同三包 scoped `go vet` 退出 0。`make quality` 对 main 固定基线退出 0；
  先报两处 fixture 分派函数和一处选项列表长行，已将列表自然分行，测试 fixture 保留单一受控协议状态机职责。
  最终 quality 仍退出 0，仅保留 controlFixture.handle 143 行、fakeServer 139 行两处测试模拟器 advisory；
  未新增生产模块混杂职责，不为数字拆成转发框架，不把 advisory 当作自动合并批准。
  文档检查：104 条连续需求、19 个任务/19 组场景、完整责任映射、78 个本地链接通过；
  gofmt、工作区及 staged diff 空白检查通过，原 C07 与 R6 文档检查点均核实干净且未改变。
- 全仓 build/check/test 仍保持此前 SQLite 下载阻断，未重试原下载、换域/代理/缓存或执行器。
  当前只本地保存；无 push、产品 PR、外部审查、合并或真实订阅消费。C01 与真实双 harness 出口不标完成。
- 下一依赖边界：C02 的持久 Task/Run/授权与最小事务入口仍需要 SQLite 模块，C03–C06 的跨重启/事件效果/输入队列/请求账本依赖它。
  C08 的适配代码按既定顺序需 C07 稳定契约与完整离线门禁；本轮不越过未满足依赖或堆未接用的通用平台。
  已推进连接层可独立回归的控制与回调两片；后续先解除官方环境策略生效及依赖验证阻断，再继续持久集成。

## 接续后 C07 — 成功响应解码失败围栏（2026-11-03 UTC，本地离线切片）

- 接收并独立验证私有源码交接：输入固定 `c8c45862e7571a77d55ac5e148b8b35bdce874f1`，
  base `efa1ec1f8191b5fd4530cde6678d5b2e05fc4b58`；原 C07、R6 规划和产品三个分支保持原 SHA。
  R6 `1189e104b02c8fde0adaa94a2c0ce4c4a2bb1e23` 已为产品祖先，没有再创建 merge 或重写旧实现。
  本片工作分支为 `codex/c07-response-result-fencing-20261103`，原始检查点独立保留。
- 先在未改生产代码的输入上增加手写 fake 子进程回归：`turn/start`、`turn/steer`、`turn/interrupt`、
  `thread/read` 分别返回合法 envelope 下的数组或标量成功结果。八个子例均真实复现缺口：
  只返回 `ErrProtocol`、Peer 仍可用、显式 Close 前后续请求确实写入 fixture journal、其他 pending 未被释放。
  red 监督退出 1，包耗时 8.346s；明确 RPC 拒绝与发前取消两个对照通过；进程停止和临时根删除均确认。
- 最小生产修复仅在 `Peer.applyResponse`：明确 `RPCError` 优先原样返回；调用方要求解码的成功结果
  无法解码时复用 `invalidResult`，关闭连接并返回 `ErrOutcomeUnknown` 与 `ErrProtocol`。
  三个响应等待分支统一调用该方法；未改 pending map/通道生命周期、原生调用目标或 `nil result` 的忽略语义。
- green 对完整 `./internal/agent/appserver` 跑现有及新增夹具，监督退出 0，包耗时 1.472s，
  52 个测试/子测试 pass 事件、无 fail/skip；所有权监督确认进程停止、临时根删除，无残留测试根。
  关键断言均先于测试显式 Close：unknown/protocol、连接失效、后续 Call 被拒且 journal 不再增加、
  其他 pending 有限退出；随后另以 Close 的 `TreeStopped` 确认实际进程树停止。
- 两轮均用官方 Go 1.27.2、`GOTOOLCHAIN=local` 和已验证模块缓存；三个 live/catalog opt-in 从子环境删除，
  `GOPROXY=off`，`GOMAXPROCS=1`，监督上限 600s、空闲门槛 8GiB、临时根上限 4GiB。
  Go 参数为 `-json -p=1 -count=1 -timeout=3m`；red 仅选上述回归/对照，green 跑完整本包，均非 race。
  本协议夹具包已只读确认不要求 Git 祖先中立；仅本包获准使用 ignored 临时根，未削弱 mcpconfig 守卫。
  本地原始证据在 `.cache/c07-response-fencing-lau0d937/{red,green}/`，各含命令环境、JSON 测试日志和结果回执。
- 当前只证明此连接层源码与手写离线夹具；不是 native transcript、真实模型/账号调用或生产 Runner 接入。
  C01 的真实实例/认证、C02 的持久 Task/Run/权限和 C03–C06 完整控制链仍未完成。
  本片仅本地保存，未 push 或创建 PR；当前候选的适用门禁、完整门禁和独立代码/安全审查未完成，不能据此发布或合并。
  正式中心继续暂停，自动派发关闭；未部署、发包、启动赛车实验或创建定时任务。

## C02 — 最小持久任务账本（2026-11-03 UTC，本地离线切片）

- 输入固定为 C07 修复 `e47c435a1fe21be30f5bfed11b1c728fccfbb29b`；独立分支
  `codex/c02-task-ledger-20261103`，不重写旧 C07，不提前实现 C03/C04 平台。
- 新 `internal/runtime` 提供 experimental in-process Ledger：Task 提交/读取、完整上下文快照更新、
  显式 Run 登记/读取、固定 Run/代际的 continuation 记录，以及本地取消和输入读取。
  Task 只固定 App；每个 Run 单独保存 instance/config、node、harness、model、effort、授权版本和不可变 ContextID。
  `registered/not_started`、`recorded` 都不是原生启动、送达或消费；取消不伪造原生停止证明。
- Manager 仅是可信宿主已持 Store 的配置能力，不暴露给旧 Owner/node/chat 或应用路由。
  管理主体显式登记 App/actions/instance-node scopes；Ledger 校验当前持久 token hash/权限及 ownership，
  不把调用方填写的 Principal 或 Scope 当认证。App/instance/node/harness 归属不能覆盖换绑。
- 复用现有 SQLite records 主键与事务，不改 schema 或旧开发 Task/Run。
  独立 `runtime.*` kinds 不进入旧调度器；当前权限和目标 scope 先于 Replay，首次写入才做 CAS/状态检查。
  source 以 app/source/event/task 确定性复合 ID 去重，异内容/目标冲突，显式多 Task 扇出保留。
  精确历史回执不重复写状态或审计，不授予将来执行权限；状态、输入、audit/outbox 通知与回执同事务。
- 真实 SQLite 主链路 Submit→RegisterRun→关闭/重开→ReadTask/ReadRun 首次通过（包 0.018s）。
  初轮 nonrace 的 runtime/store 共 23 个测试/子测试 pass；补充跨重启取消/回执及 Run 回滚检查后，
  同两包 race 再通过：runtime 2.013s、store 4.760s，23 pass、无 fail/skip。
  覆盖撤权后缓存拒绝、跨 App/目标、配置版本、来源幂等及扇出、不可变旧快照、旧 Run/代际拒绝、
  CAS 唯一胜者与最后 Remember 失败下六种 mutation 的完整回滚。所有监督回执确认停止/清理，无残留。
- 验证沿用官方 Go 1.27.2/`GOTOOLCHAIN=local` 和已验证缓存，三个 live/catalog opt-in 从子环境删除；
  `GOPROXY=off`、`GOMAXPROCS=1`、`-p=1 -count=1 -timeout=3m`，监督 600s、8GiB 空闲/4GiB 临时上限。
  本片不依赖 Git 发现；本地证据在 `.cache/c02-ledger-v9pki8jx/`，测试命令、源码快照、日志和回执分阶段保存。
- 下一最小依赖是消费此账本的显式会话/Run 控制端口：再按实际需要落实 C03 绑定/单写/重启 unknown 围栏，
  C04 事务事件/效果仍留在其原任务，不将旧 outbox 通知当可靠执行效果。
  当前没有 native Session、harness 执行、Wake/dispatch、HTTP/CLI/MCP 路由或生产 Runner 接入。
  本片仅本地保存；完整门禁、正式代码/安全审查和真实 harness 未通过，未 push/创建 PR/合并。

## C03 — 显式会话绑定与 unknown 围栏（2026-11-03 UTC，本地离线切片）

- 输入固定为 C02 `62495534b2921b873c4174c09cef8b0ed0fabd3c`；独立分支
  `codex/c03-session-binding-20261103`，原 C02/C07 及三个交接 refs 保留，不扩展 C04 事件平台。
- 新窄接口是 PrepareBinding、显式 Produce、仅账本 ReadBinding、已知闲置自有绑定 Release 和
  显式 RecoverUnknown。宿主构造 Producer 不改账本或调用 native；Create 输入不含 Task/context 正文，
  不调用 Turn/start。没有生产 C07 接线、原生 read/resume、忙碌/unknown 资源调解或自动恢复。
- `session.control` 必须明确授予，旧 run.register 不含原生权限。固定 Run/授权版本、目标/config/context、
  profile/workspace/protocol/mode 引用；当前授权和 scope 先于 replay，native I/O 在 SQLite 事务外，
  pending command/owner 先落盘，完成时再验当前权限和 owner/代际。重复/并发调用不会再次 Create。
  新 Producer 或重开 DB 不接管旧资源；RecoverUnknown 仅推进围栏，迟到结果留在原 command，不推进新 binding。
- 逻辑 Task/Run/Binding 与 provider native ID 分开保存；观察到 ID 但配置不符、撤权或确认写入失败，
  保留原 command 的观察和停止回执，控制状态为 unknown，不静默回退或重建。
  已 pending/bound/unknown 的 Run 不能走旧 C02 本地取消捷径；Release 只有匹配实际 TreeStopped 后
  才记录 released/session_stopped，保留 Task/context，与 Task 取消分开。
- 真实 SQLite 和计数 port 验证准备回滚不调用 native、确认事务失败后不重发、并发单写、重启不调用、
  旧 owner/代际迟到围栏、撤权、配置不符、明确拒绝/发前取消，以及缺停止证明不得释放。
  自有 fake 协议子进程另验证 Create/Stop 不持 DB 事务和真实进程树停止；这不是原生 transcript 或真实 harness。
- 只读预审发现明确拒绝后安全清理的 stop proof 仅在内存校验、未持久的问题：新增重开 DB 断言，
  初次测试调用签名编译错后修正，随后真实 red 复现 CleanupStopped=false/command.Stop 为空。
  最小修复在确认事务内重验并保存 proof；重开后 unbound/not_started 与持久停止证据一致。
  修复后的 runtime/store nonrace 与 race 均退出 0，各 37 个测试/子测试 pass、无 fail/skip；监督停止/清理确认。
- 沿用官方 Go 1.27.2、`GOTOOLCHAIN=local`、已验证缓存和 GOPROXY=off；三个 live/catalog opt-in 删除，
  GOMAXPROCS=1、-p=1、3m 测试/600s 监督、8GiB 空闲/4GiB 临时门槛不变。
  分阶段原始命令/源码 hash/日志/回执位于 `.cache/c03-binding-20261103/`，不把局部检查代替完整门禁。
- 本地源码和离线夹具切片；完整 mcpconfig 中立 Git 临时环境项仍阻断，未削弱 guard 或重试只读目录。
  正式 GitHub 两审、真实 harness/C01 出口未通过，未 push/创建 PR/合并/部署；中心暂停、派发关闭。
  下一最小片仍是 C03 的显式原生 read/resume 与 C07 薄接线及固定身份验证，不自动补发工作或扩大 C04。

## 2026-11-04 — 恢复验证与独立规划同步

- 固定产品 HEAD `ab0e2068ee42face7516acfaa6fd559fc7ab0c11`，parent `eb67ce2d3fb95b89a73e03eefe1f46f2e63b132d`，
  tree `3e9ae2362bcbfe19b215b9f0d329165d2757e3a6`；恢复核实工作树 clean、原十三个保护 ref 不变。
  独立规划 PR 的文档输入为 `1189e104b02c8fde0adaa94a2c0ce4c4a2bb1e23`，产品实现位于上述独立检查点，未混入该规划 PR。
- 原检查点已通过相关四包 acpclient/appserver/process/jsoninput 普通与 race 各172 Test/subtest pass，
  全部 vet/build、quality(base efa, CI=true) 与八项隔离生成文件逐字节比对均退出0；旧回执不是新 head CI 的替代。
  旧精确 HEAD 回执：`.cache/c08-prompt-text-20261103/committed-head-checks/summary.json`，
  SHA-256 `4e7a7b5fd24ba8d49a6f5c1eb8aa215decf1392396df03d7e6464eda4747a7ef`。
- 2026-11-04 04:42 UTC 起按正常有界 supervisor 在同一 ab0 重新执行上述四包普通/race，各172 pass、四包均0，
  owned 进程停止/临时根清理确认；全 vet/build、quality 与八项 drift 再通过，源码/refs 未变。
  新回执：`.cache/resume-validation-20261104-kzvd5kzc/summary.json`，
  SHA-256 `68de023c9e872a316d8dd552fce9bef4c0bb3039e3687dfe7fd0961f7753984b`。
  这些路径均在 `/workspace/Coordica-continuation-20261103/` 下，是未上传的本地证据，不宣称公开 CI/日志已有相同结果。
  首次恢复 runner 因 JSON bool 嵌入 Python 的格式错误在测试前退出，单列 startup failure，不计产品 red 或测试通过。
- 本地完整门禁保持 blocked：mcpconfig 对临时目录逐祖先 Lstat `.git`，当前已知获准临时根存在平台标记。
  本次仅做一次只读 metadata 复核；未删除/换路径绕过/跳测试，也未重试先前 read-only `/var/tmp` 动作。
  正常 ignored TMP 仅用于不依赖该中立条件的上述协议/进程夹具；不把其172项结果当全仓通过。

| 证据层 | 本批事实与边界 |
| --- | --- |
| source / checkpoint | ab0 保留 C02–C05/C07 与 C08 初始化、Session、metadata、terminal text Prompt 局部代码；未进入 main，C06 仍规划中，C08 配置/Load/runtime 接线未完成 |
| fixture / local regression | 手写离线 Go JSON-RPC、SQLite 与进程夹具；ab0 新旧精确回执通过，不冒称原生录制或 provider 兼容 |
| local code / safety review | ab0 的审定 diff SHA `a13a5b0625157a645a32df19c00833cc80aa2130111fc5e550d2299154a1e20f` 有两项明确本地结论；容量失败与已完成 MESSAGE 分开核对，恢复后内容未变 |
| GitHub / formal review | 父会话标准推送 checkpoint 并核准原 hash；恢复核查时 open PR 为0。当前文档候选准备后由父会话创建 draft/触发正式两审，实际 PR/head/CI/回应另行记录 |
| live / stage exit | C01 真实认证与 C07/C08 原生持续执行、工具/审批、有效 model/effort 仍未验；无生产中心/部署/发包/自动派发/定时，不据代码或 fixture 关闭阶段出口 |

- 父会话已确认 checkpoint 的精确 ab0 触发 [CI run 41774760591](https://github.com/5intro/Coordica/actions/runs/41774760591)。
  本恢复记录时仍 in_progress，仅记录 pending 和链接，不把部分 job、旧 main CI 或本地172项写成三平台完整通过。

- Nov4 增量相对1189更新 CLOUD_EXECUTION/ROADMAP/PROGRESS，并限定 DESIGN/VALIDATION/REQUIREMENTS 三页的历史基线表述，共六份文档；
  拟 PR 相对核查的 main 输入 efa 包含既有 R.6 十文档及这六文件追加，总计仍十文档。验证限定质量与必要链接检查，不重复无关产品单测或继承 ab0 为本片全部 CI。
  受影响检查与质量通过可创建 draft；main 合并仍按准确最新 head 三平台 CI、代码/安全两项明确结论及最终版本核验。
  用户已覆盖旧 quota 停线和临时 local-only/no-PR；同 `gpt-6.1-sol` / `ultra`、C09–C12 仅准备及所有 live/凭据/部署禁令保持。

## C07 core — 既有源码独立发布准备（2026-11-04 UTC）

- 源码固定 `e47c435a1fe21be30f5bfed11b1c728fccfbb29b`；独立工作树/分支 `codex/publish-c07-core-20261104`。
  只整合已审规划 `84f01e2b46b1422a9eda8a3c7b8b497fd1325611` 的文档，保留全部 C07 历史与原始 refs；Go 逐文件保持 e47。
  本树仅新增 C07 app-server 传输、typed thread/turn 控制、原生问题/审批答复和异常成功响应围栏；旧驱动不改。
  不导入 C02–C05/C08 或持久 runtime 接线，不新增产品行为，不把 offline 夹具称真实 harness。
- 完整发布差异以规划84f为比较输入，正式 base 若变化由父会话再核；本地复审覆盖完整源码与文档差异，不能只审本次合并文档。
  新增协议包直接依赖 process/jsoninput，并纳入未改的 legacy agent 包回归旧驱动兼容；acpclient 不存在，不运行它。
  appserver/agent/process/jsoninput 普通与 race 均279 Test/subtest pass、4包退出0；各有3项真实 harness/catalog opt-in 测试按未开启正常 skip，未将它们写成通过。
  两轮 Go 哈希不变，owned 进程停止/临时根删除确认；全 vet/build、quality（固定84f为发布比较输入、CI=true）退出0。
  隔离 contractgen 的8个输出与精确 e47 HEAD blobs 逐字节一致；只整合文档，不借旧 ab0/5e39 的测试批准本候选。
  `.cache/publish-c07-20261104/` 保存完整命令/env、源码 SHA、测试日志、门禁与保护 refs 证据，均为未上传本地文件。
  全仓 mcpconfig 中立 TMP 环境项仍 blocked，不重探/删 marker/绕守卫；受影响通过不是全仓通过，真实 harness/认证仍未验证。
  旧低10%/临时localNoPR限制已被Nov4授权覆盖；同Sol/Ultra、不live/凭据迁移/部署/dispatch/timer及准确head正式两审/三平台CI要求保持。
- 父会话已推送配置片 `5e39f779df85b819857d2b672f6f98daab8214d5` 并创建另一个 stacked [draft PR #32](https://github.com/5intro/Coordica/pull/32)，base为冻结ab0；
  正式code/security触发已成功且本记录时 running/pending，不借该候选的回执批准本C07 core。配置分支/规划84f与全部原始refs仍受保护，本writer未作线上动作。

## C02 — 既有账本独立发布准备（2026-11-04 UTC）

- 源码固定 `62495534b2921b873c4174c09cef8b0ed0fabd3c`；独立工作树/分支 `codex/publish-c02-ledger-20261104`。
  整合已发布 C07 候选 `e4a64a829aa0cd34acbde72c99e8afe5fd892ac0` 的文档，全部 Go 文件保持原6249，保留所有旧历史、日志所在工作树与refs。
  本公开增量仅11个 runtime Go文件及README：Task/context/input、显式Run登记/读取、本地未启动记录取消、host-only Manager及当前持久授权/幂等/CAS/事务回滚。
  C07 core作为既有依赖保留；不导入C03绑定/C04事件/C05工作/C08 ACP，构造Ledger不启动harness/worker/dispatch或服务，旧transport路由不改。
- 固定公开比较输入为e4a；PR33依赖尚在正式安全审查/CI时可准备stacked draft，合入与否及实际main由父会话精确复核。
  本地复审覆盖该输入至候选的完整源码/README/发布docs差异，不只审此次文档合并；本树registered/not_started/recorded不冒称原生执行或TreeStopped。
  runtime/store/domain/jsoninput 普通与race均82 Test/subtest pass、4包退出0，无fail/skip；真实本地SQLite覆盖重开、撤权、scope、CAS、幂等和末段回滚。
  两轮Go哈希不变、owned停止/临时根删除确认；全vet/build、quality（固定发布输入e4a、CI=true）退出0，隔离生成8个contract与精确6249 HEAD blobs逐字节一致。
  `.cache/publish-c02-20261104/` 保留命令/env、源码哈希、原始日志、门禁与refs回执，均是未上传本地文件，不借原检查点测试或其它PR结果。
  全仓mcp中立TMP环境项仍blocked，不重探/删marker/绕守卫，无真实harness/凭据迁移/部署/派发/timer；这些受影响检查不是全仓通过。
- 父会话本次提供的线上快照：规划PR31已按准确84f合并到main28e31b2，规则/内容树等于原84f；
  [PR33](https://github.com/5intro/Coordica/pull/33) 的e4a代码审查明确clear、安全/CI pending；[PR32](https://github.com/5intro/Coordica/pull/32) 的cfg5e39双formalclear，CI仍待核且冻结baseab0不可merge。
  不借这些回执批准本C02，writer不作线上动作；正式准确新head双审/三平台CI、依赖合入及最终版本核验保持。

## C03 — 既有绑定与已知披露修复发布准备（2026-11-04 UTC）

- 源码输入 `2e2107f73519bd85faddd3407bf3a7db22083753`；独立分支 `codex/publish-c03-bindings-20261104`，公开比较输入为C02候选 `95827cdf54d35f347afcd0f287f88fc3f495765e`。
  先只整合该候选文档，保存全Go逐字节等2e的本地基点；保留所有旧源码、refs和日志所在工作树，不盲reset/rewrite。
- 两项只读复核确认原2e Produce失败最终出口会保留过期调用方可As取得的私密native/cleanup错误链，cleanup无proof时还能跳过finish复验。
  选择仅回移6ea的post-quarantine disclosureFence出口及helper；不提取perform，不导入SessionPort/read/resume/runtimecodex/C04/C05/ACP。
  原生产binding_produce字节/hash先归档；新Create-only回归必须在原2e生产上真实red，再最小green，历史6ea red不作为本候选实跑。
- 首次准备基点时，PR33精确protected-default merge被自动审批拒绝，父会话向用户请求具体授权、当时结果pending；不得换工具/autoMerge/pushmain绕过或重试。
  PR34/32依赖hold，writer无线上动作；C03只读准备/本地修复不授外部main合并权，真实harness/凭据迁移/部署/dispatch/timer禁令及C09–12仅准备保持。

## PR34 — 通用 Run 可选 Model/Effort（2026-11-04 UTC）

- 输入为已发布旧候选 `95827cdf54d35f347afcd0f287f88fc3f495765e`；保留本地备份 `codex/c02-publish-checkpoint-95827-20261104`。
  原生产 run.go 字节/hash先归档；旧82普通/race、CI/两审结论不覆盖本次修复的新head。
- 父会话与两只读预审确认 generic validTarget 强制 Model/Effort 非空会拒绝合法 native-harness 选择。
  最小修复仅让二者各自 empty-or-valid-identifier（非空仍≤128字节、UTF-8、无空白/控制）；
  空表示未指定，指定值原样进入 Run 快照与幂等 digest，不补默认、不选优、不fallback、不改变实例/node/harness/version/workspace必填或当前授权/CAS。
  registered/not_started 不证明可执行；具体原生适配器仍可拒绝缺少其必需配置，C07 model校验与PR32 native-reported范围均未放宽。
- 新真实SQLite回归先在原95827生产上red：5 fail事件/15 pass、退出1，三种省略组合先被ErrInvalid拒绝（含父4fail），
  另一个scope对照同样在授权前被语法校验挡住（1fail，不是权限绕过）；非法非空/必填字段反例及完整显式对照通过。
  最小两行生产条件修复后，同一测试字节的20项专属回归通过；停止/临时根清理确认，无真实harness。
  新四包 runtime/store/domain/jsoninput 普通/race各102 Test/subtest pass、4包退出0、无fail/skip，源码哈希一致与停止/清理确认。
  全vet/build、quality（固定e4a、CI=true）退出0，8个隔离contract与95827对应HEAD blobs逐字节一致；不借旧head通过，也不把局部结果当全仓mcp门禁通过。
  证据 `.cache/c02-optional-options-20261104/` 含原run.go、red测试原字节、命令/env/源码SHA及raw回执；均为未上传本地文件。
- C03本地docs-only基点 `a255110488df0c6ff07595645192b393f18c6e84` 已暂停，581Go保持2e，尚无新Create/Release红测或生产修复；
  已知Create与Release私密错误披露均必须修复后才可发布，恢复时也须携本C02修复，不能重引强制选择。
  PR33 protected-default精确merge首次被自动审批拒绝；父会话取得补充可信用户原文授权后，只对同工具/同动作/expected e4a 重试一次成功。
  PR33现已closed/merged，实际main为 `ed6e96f80c649468751ad62dce19c62700e27cb2`（parents28+e4a），tree `bc0df16f33c93ac1fc1733d581e627add55f16be` 与e4a完全相同；没有自approve或绕过。
  本C02修复改用该实际main比较，父会话已将原PR34 retarget main，操作时head仍为95827/draft true；新修复head须重做CI/正式两审，旧95827含已知finding不能合并。
  PR32依赖hold不因此解除，writer无线上动作。
- Owner已撤回过程中短暂的high继任偏好，最终指示为当前及后续开发轮次均继续 `gpt-6.1-sol` / `ultra`；
  本轮未作模型切换或重启，不将实施选择转成产品Run默认选项；不care剩余额度与其余无live/凭据迁移/部署/dispatch/timer、C09–12仅准备的边界保持。

## C03 — 继承C02可选配置并修两类披露出口（2026-11-04 UTC）

- 从已保存的docs-only基点 `a255110488df0c6ff07595645192b393f18c6e84` 恢复，先整合C02修复 `462de7eaf59c1893612745ad2d82a0bc3a6cb5ab`。
  继承的Go差异只有run.go可选校验与optional_target_test.go，其余Go仍为原2e；保存继承基点后才加新Create/Release回归，不覆盖可选修复。
- Create只携6ea已知post-quarantine披露围栏；Release另按bindingFor(false)的合法清理权限复验，允许目标配置退役后当前同主清理。
  撤权/移scope/RecoverUnknown旧owner的私密错误链不得从As取回，原command观察/Stop事实保留、unknown/新代次不被迟到回执推进，不重发。
  两个生产原文件先归档，各自新真实red后最小green；实际owned Go夹具Wait/TreeStopped与逻辑状态分开，不能用历史6ea red冒称新候选实跑。
- 不引perform抽取、native read/resume薄组合、C04/C05/ACP或C09–12实现。当前及后续仍Sol/ultra；PR33已merged ed6，PR34已推462；父会话已核准确head正式代码/安全审查均无finding，三平台CI仍由父会话跟进。
  writer只做本地安全开发，不push/approve/merge；fullmcp中立TMP阻断保持、不重探/绕守卫，无live/凭据迁移/部署/发包/赛车/dispatch/timer。

- 继承基点为 `c6402f5ca835f93801416a5107d21a605aee837c`（parents a255+462de7）；Go相对2e仅继承C02的run.go与optional_target_test.go。
  原binding_produce.go/binding_release.go字节归档后，各自使用新离线测试真实复现：Create red退出1、5 fail/3 pass；Release最终red退出1、7 fail/4 pass。
  失败均为过期调用方可As取得私密native/cleanup Data，合法拒绝及退役配置清理对照通过。Release初稿仅去除无用context占位，最终red另存且不冒称两稿字节相同。
- Create在quarantine后独立复验当前原执行授权/配置/owner-generation-command；Release在quarantine后按当前cleanup权限复验，保留同主退役配置和grant版本变更后的合法清理。
  失效只返回有限安全分类，原生/Stop/持久化私密错误链不可达；仍有权的明确拒绝/自身unknown保留原分类与诊断，原command观察和真实Stop事实仍持久化。
  本片相对继承基点仅改这两个生产Go文件，新增三份回归/fixture；其它Go保持，未混入后续Read/Resume实现。
- 同测试字节的专属green共19项通过；runtime/store/domain/process/jsoninput五包普通与race各174 Test/subtest pass、5包退出0、无fail/skip。
  两轮源码SHA逐文件一致，owned进程停止/临时根删除确认。typed BindingPort故障为provider-neutral离线夹具，不是原生协议录制或真实harness；
  夹具先证明owned child非nil，再取实际Stop/drain/Wait的TreeStopped。无proof分支只丢弃对上回执，内部物理停止证据单列，不手填停止证明。
  撤权/移scope/Recover迟到结果检查原command的Observed/Stop、重开SQLite、不重发、新Binding/Run完整不变及audit/idem无private数据。
  `.cache/c03-disclosure-20261104/` 保存原生产/测试字节、red/green日志、命令/env/源码SHA及停止回执，均为未上传本地证据。
- 父通知安全系统拦截，相关核查已停止、WIP未提交/推送，未重试或绕过；本线程没有收到拒绝详情。

- 全仓vet/build、quality（固定公开比较输入462de7、CI=true）退出0；quality有11条数值advisory，须按语义复审，不当成零提示或自动否决。
  隔离contractgen的8个输出与继承基点c640对应HEAD blobs逐字节一致；新回归不改契约生成输入。
  本地完整mcp中立TMP前提仍blocked，未重探/重试只读目录/删marker/绕测试；受影响174项不是全仓通过。
  本片完整发布范围按462de7至最终候选比较，必须重新本地代码/安全复审，并由父会话按实际新head取得正式两审与三平台CI；不继承旧2e/6ea或PR34结论。

## 独立进度同步 — PR34合并与PR36门禁（2026-11-04，08:24 UTC事实快照）

- 本片从允许的PR36固定 `dee1bb46190a37ef6c3e2adcabe56af42c63413e` 建立独立文档工作树/分支 `codex/progress-status-20261104`；
  仅改ROADMAP与本记录，Go文件零变更，不读取或改动已停工作树，不运行其测试，不改变PR36 head。
- 父会话已官方核准 [PR34](https://github.com/5intro/Coordica/pull/34) closed/merged：main为 `26e5c2f3b82b43070b676d402f6aca25bb0b3f0f`，
  parents为 `ed6e96f80c649468751ad62dce19c62700e27cb2` 与 `462de7eaf59c1893612745ad2d82a0bc3a6cb5ab`，
  tree `e5075cf15abbf3565efd5bc077d40bf39e279d7b` 精确等于462；六项CI及该head正式代码/安全结论均明确通过，未自行approve。
- [PR36](https://github.com/5intro/Coordica/pull/36) 固定head为dee1bb，tree `2a3abff3ea033c49e6658021010fe13e43f22bcf`；
  完整19文件diff SHA256 `6b9270df7f57c0527dff3ce190d07ed41b0078d368379696a1769e5e9ca95779`。
  准确head五包普通/race各174项通过，全vet/build/quality及8项隔离契约比对通过、两项完整publication本地复审均0；这些不替代正式门禁。
  已retarget实际main26；父会话核main整树等于原比较输入462，两候选的two/three-dot四份diff一致，不改写候选。
  [正式Code结论6625816001](https://github.com/5intro/Coordica/pull/36#issuecomment-6625816001) 与
  [正式Security结论6625852702](https://github.com/5intro/Coordica/pull/36#issuecomment-6625852702) 均明确clear。
  截至本事实快照，[push CI 41796177251](https://github.com/5intro/Coordica/actions/runs/41796177251) 与
  [PR CI 41796379361](https://github.com/5intro/Coordica/actions/runs/41796379361) 仍running，尚未merge；不把部分job或旧head通过写成六项全过。
- 本地fullmcp中立TMP前提仍blocked，不重探/删marker/重试只读目录/跳守卫；真实harness、认证和stage exit仍未验。
  当前及后续Sol/ultra；ACP/store由别会话负责。无live、凭据迁移、部署/发包/赛车、自动dispatch或timer，中心暂停保持。
  本文档片只做quality（base dee1bb，CI=true）和本地链接核查，不为文字状态新增单测；外链仅记录父会话核验事实，不冒称本writer联网复核。
  当时待父会话提供实际合并状态；最终事实见下一记录。本writer不push/PR/approve/merge。

## 独立进度同步 — PR36实际合并（2026-11-04，08:50:33 UTC）

- 父会话已官方核准 [PR36](https://github.com/5intro/Coordica/pull/36) closed/merged：main为 `f7edb6b2ecd932cdcf901603a9202851dc46f5cf`，
  parents为 `26e5c2f3b82b43070b676d402f6aca25bb0b3f0f` 与 `dee1bb46190a37ef6c3e2adcabe56af42c63413e`，
  tree `2a3abff3ea033c49e6658021010fe13e43f22bcf` 精确等于dee1bb；源分支保留，父会话首次API合并成功、未自行approve。
- 准确dee1bb的 [push CI 41796177251](https://github.com/5intro/Coordica/actions/runs/41796177251) 与
  [PR CI 41796379361](https://github.com/5intro/Coordica/actions/runs/41796379361) 六个job均success；
  [Code6625816001](https://github.com/5intro/Coordica/pull/36#issuecomment-6625816001)、
  [Security6625852702](https://github.com/5intro/Coordica/pull/36#issuecomment-6625852702) 明确clear，无threads/review submissions。
  ready后同输入的 [coverage6626665813](https://github.com/5intro/Coordica/pull/36#issuecomment-6626665813) 保留上述head、base与门禁覆盖；不把本地复审当正式approve。
- PR35 ACP旧head `0db1275d0aefb31180b784fe67c805f3e6e956af` 的旧三平台结果不覆盖mainf7；父会话正协调纯Git新组合与freshCI，待新组合门禁，不替该会话声明通过。
- 本片继续仅ROADMAP/PROGRESS，Go零手工变更；quality按实际mainf7、CI=true与本地链接核查，不新增单测，不触PR36源分支或已停工作树。
  本地fullmcp前提仍blocked，真实harness/stage exit未通过；Sol/ultra、无live/凭据迁移/部署/发包/赛车/dispatch/timer及停止边界保持。
  等父会话整体main推进稳定后提供最终发布基线，再协调独立文档发布；本writer无push/PR/approve/merge动作。

## GitHub进度checkpoint — PR35/37新组合门禁（2026-11-04，09:19 UTC事实快照）

- main仍为 `f7edb6b2ecd932cdcf901603a9202851dc46f5cf`，PR34/36已实际合并。当前文档checkpoint仅ROADMAP/PROGRESS，Go全部精确mainf7，
  供父会话标准Git推送给用户拉取，不开docs PR、不改main、不改变35/37测试目标；本writer不push/PR/approve/merge。
- [PR35](https://github.com/5intro/Coordica/pull/35) 新head为 `5a17540e0fc24ce314fb247765a26762aa360e8d`，parents为原 `0db1275d0aefb31180b784fe67c805f3e6e956af` 与mainf7，
  父核tree前缀 `88638e3`；14个ACP文件字节未改、其余全部来自main。fresh本地normal/race各172项及vet/build/quality（base f7、CI=true）/8项契约比对通过。
  新head [Code6627050142](https://github.com/5intro/Coordica/pull/35#issuecomment-6627050142) 与
  [Security6627082784](https://github.com/5intro/Coordica/pull/35#issuecomment-6627082784) 明确clear；
  [push41804449539](https://github.com/5intro/Coordica/actions/runs/41804449539) 与
  [PR41804456488](https://github.com/5intro/Coordica/actions/runs/41804456488) workflows仍running，未merge；旧0db/旧main26的CI不复用。
- [PR37](https://github.com/5intro/Coordica/pull/37) 新head为 `98cdeeaaf2ff10553b8ec14320cb4ea604251ce5`，parents为原提交前缀 `d9a2c9c` 与ACP5a，
  父核tree前缀 `33f6f692`；3个Store文件保持原d9字节，其余全部来自5a。fresh本地normal/race各148项、app窄race27项及vet/build/quality（base5a）/8项契约比对通过。
  新head [Code6627200734](https://github.com/5intro/Coordica/pull/37#issuecomment-6627200734) 与
  [Security6627227956](https://github.com/5intro/Coordica/pull/37#issuecomment-6627227956) 明确clear；
  [push41805818668](https://github.com/5intro/Coordica/actions/runs/41805818668) 与
  [PR41805828333](https://github.com/5intro/Coordica/actions/runs/41805828333) workflows仍running，未merge。
  当前PR37暂以ACP分支5a为stacked base，仅表示发布集成顺序35→37，存储API保持provider-neutral，产品依赖不改；
  PR35合入后须核main整树等价、retargetmain及新门禁覆盖，不能将PR37合并进ACP分支。
- 上述ACP/Store源码与测试由别会话及父会话核准，本writer只记录给定事实、不修改这些源码，不把局部回归或正式clear写成尚未完成的六CI通过。
  本地fullmcp仍blocked、真实harness与完整stage exit未验；当前及后续Sol/ultra、无live/凭据迁移/部署/dispatch/timer和停止边界保持。
  本checkpoint仅quality（base mainf7、CI=true）及本地链接核查，无Go测试；后续35/37 main稳定后再整合最新main与最终两文档、fresh新head门禁，旧checkpointCI不冒作后续通过。

## 独立文档同步 — PR35实际合并与PR37 owner新head（2026-11-04 UTC）

- 父会话已官方核准 [PR35](https://github.com/5intro/Coordica/pull/35) 于09:49:43 UTC closed/merged；main为 `58d953bf675f4b4903743c38770f978ac2419d1d`，
  parents为 `f7edb6b2ecd932cdcf901603a9202851dc46f5cf` 与 `5a17540e0fc24ce314fb247765a26762aa360e8d`，
  tree `88638e3d2961caf85febfb45650a7cf19de3e70e` 精确等于5a，ACP源分支保留。PR34/36已合并事实保持，root为唯一main合并执行者，未自行approve。
- 准确5a的 [push41804449539](https://github.com/5intro/Coordica/actions/runs/41804449539) 与
  [PR41804456488](https://github.com/5intro/Coordica/actions/runs/41804456488) 六个job全部success；
  [Code6627050142](https://github.com/5intro/Coordica/pull/35#issuecomment-6627050142) 与
  [Security6627082784](https://github.com/5intro/Coordica/pull/35#issuecomment-6627082784) 明确clear，threads/review submissions为0，
  同输入覆盖保留于 [coverage6627773985](https://github.com/5intro/Coordica/pull/35#issuecomment-6627773985)。C08仍是partial offline实现，不代表真实provider、认证或完整stage exit通过。
- [PR37](https://github.com/5intro/Coordica/pull/37) 旧98的 [push41805818668](https://github.com/5intro/Coordica/actions/runs/41805818668/job/126492445128) Windows失败保留。
  owner现已推独立修复 `41d40a47048cc8465bea1fb32ac9e79212270308`（parent `98cdeeaaf2ff10553b8ec14320cb4ea604251ce5`，tree `a97f1feb3c66967a4e0e43c59b1cf4832df53c83`），
  当前公开范围为Store三文件加Runner测试夹具一文件，owner源码由其独占，本writer不修改或诊断。
  父会话核main58整树等于原ACP比较输入5a，old/new two/three-dot四份diff SHA256均为 `20e949095b9d55377115131dd7b68128e7ed33de2ff4ed955f58f1329484caab`，
  已retarget PR37到main58，并保存 [coverage6627878341](https://github.com/5intro/Coordica/pull/37#issuecomment-6627878341)。存储API的provider-neutral产品依赖不变，不将37合并到ACP分支。
  新41的 [push41810259308](https://github.com/5intro/Coordica/actions/runs/41810259308) 与
  [PR41810266610](https://github.com/5intro/Coordica/actions/runs/41810266610) 仍running；必须独立取得该head formal/CI，不用旧98或本线程未提交WIP的结果批准41。
- 本文档分支通过正常Git将实际main58整合进先前2ec checkpoint，无非文档冲突，Go/ACP/Store未手工修改；相对actual58仅ROADMAP与本记录。
  quality固定实际main58、CI=true与本地链接核查，无单测/真实harness；暂停工作树、源码和日志均不访问，停止边界不扩写。
  本地fullmcp仍blocked，当前及后续Sol/ultra，无live/凭据迁移/部署/发包/赛车/dispatch/timer，中心暂停保持。
  本writer无push/PR/approve/merge；由父会话待整体main稳定后决定checkpoint或正式文档发布，不提前改变35/37目标，也不继承旧checkpointCI为后续新head通过。

## 文档接续 — PR37实际合并与PR38新组合发布（2026-11-04 UTC）

- 父会话已官方核准 [PR37](https://github.com/5intro/Coordica/pull/37) 于10:35:50 UTC closed/merged；main为 `cf36bc4b7dd8137bdf4b895458df166d1e0328d9`，
  parents为 `58d953bf675f4b4903743c38770f978ac2419d1d` 与 `41d40a47048cc8465bea1fb32ac9e79212270308`，
  tree `a97f1feb3c66967a4e0e43c59b1cf4832df53c83` 精确等于owner41，源分支41保留。
  API合并响应ReadTimeout，父会话随后只读官方PR closed/merged、main、commit parents/tree核实实际成功；仅一次合并操作、未重试，未自行approve。
- 准确41的 [push41810259308](https://github.com/5intro/Coordica/actions/runs/41810259308) 与
  [PR41810266610](https://github.com/5intro/Coordica/actions/runs/41810266610) 六个job全部success；
  [Code6627987090](https://github.com/5intro/Coordica/pull/37#issuecomment-6627987090) 与
  [Security6628005585](https://github.com/5intro/Coordica/pull/37#issuecomment-6628005585) 明确clear，threads/review submissions为0，
  最终同输入覆盖见 [coverage6628548897](https://github.com/5intro/Coordica/pull/37#issuecomment-6628548897)。旧98 Windows失败仍保留，不把本线程未提交WIP结果用于批准41。
- C04仅存储子集已合入，存储API仍provider-neutral；完整事件链、游标服务、原生spool/effects均未验收，不因PR37合并关闭整个C04或真实阶段出口。
- [PR38](https://github.com/5intro/Coordica/pull/38) 的旧候选前缀0a独立六CI/正式两审clear，但不覆盖新main组合。
  新head `efa6f38618ebc4a90957d7ae52c302601909d4c6` 已由父会话标准非force推到原 `codex/c08-acp-config-publish-20261104`，
  官方ref、normalized PR head/base maincf36及commit parents/tree均已核准；parents为旧0a与maincf36，tree `ee4b45355fdb09677dbe6ffab6c4dcae8b62f24b`。
  相对maincf36完整ACP14文件diff SHA256为 `0f293b3ce4bdbf188a30576c3645277a0d9dc860c20e36e6730fc4f93704ccb5`；ACP14源码精确旧0a，其余全部精确maincf36。
- 新组合fresh七包ordinary/race各365项、原Runner窄回归普通/race各3项通过，605Go字节在门禁前后不变、owned停止/清理确认；
  vet/build/quality（base maincf36、CI=true）/8项契约比对/diffcheck退出0，13个Go文件gofmt退出0。
  初始gofmt编排错误将README列入而退出2，原记录保留；仅更正列表，无源码编辑或重复Go测试。完整publication本地Code与Security各0 findings，不替代正式GitHub审查。
- 新efa6的 [push41816157555](https://github.com/5intro/Coordica/actions/runs/41816157555) 与
  [PR41816180831](https://github.com/5intro/Coordica/actions/runs/41816180831) 已启动、尚未通过；
  [Code触发6628711405](https://github.com/5intro/Coordica/pull/38#issuecomment-6628711405) 与
  [Security触发6628712644](https://github.com/5intro/Coordica/pull/38#issuecomment-6628712644) 已明确发出。
  截至10:47 UTC，准确efa6的 [Code结论6628736705](https://github.com/5intro/Coordica/pull/38#issuecomment-6628736705) 明确无major issues、已clear；Security仍待明确回执，六CI仍running未通过。
  版本覆盖见 [coverage6628710140](https://github.com/5intro/Coordica/pull/38#issuecomment-6628710140)。PR38仍draft、未合并，不用旧0a六CI/双clear批准新efa6，main仍cf36。
- 本文档分支正常Git整合actualmaincf36，无冲突，仅手改ROADMAP与本记录，其余对象精确该main；定稿以实际maincf36、CI=true做quality/diffcheck与本地链接核查，不额外单测。
  两处停止边界保持，不访问或诊断相关WIP/源码/日志；本地fullmcp仍blocked，真实provider/认证/stage exit未通过，当前及后续Sol/ultra。
  无live/凭据迁移/部署/发包/赛车/dispatch/timer，中心暂停；本writer无push/PR/approve/main合并动作，不提前改变其他候选目标。

## 合并前文档准备 — PR38正式双clear与文件归属（2026-11-04 UTC历史快照）

- main仍为cf36。准确efa6的 [Code6628736705](https://github.com/5intro/Coordica/pull/38#issuecomment-6628736705) 与
  新 [Security6628801838](https://github.com/5intro/Coordica/pull/38#issuecomment-6628801838) 均已由父会话核准明确clear；六CI仍在运行、尚未通过，PR38仍draft未合并，不复用旧0a门禁。
  先前10:47 Security pending记录为当时快照，不代表此轮最新正式审查状态；本地pub review仍与正式审查/CI/live验收分开。
- 父会话声明新独立C04 runtime事件接收/游标相关文件由另一施工会话独占；本线程仅维护ROADMAP/PROGRESS，不修改这些runtime源。
  该施工声明不构成实现、测试或模型平台实测证明。维持既有Sol/ultra工作要求，本线程未作模型配置变更，不把本地设定/启动参数说成已核准的平台实测结果。
- 当时仅准备并暂存两MD增量；实际合并后同一片整合新main定稿，不因轮询另造提交。两处停止边界保持，最终事实见下一记录。

## 文档定稿 — PR38实际合并与C08子范围（2026-11-04，11:29:01 UTC）

- 父会话已官方核准 [PR38](https://github.com/5intro/Coordica/pull/38) closed/merged；main为 `c30d4e03e11aa4dbe8f680c7cbc014eda0fa0978`，
  parents为 `cf36bc4b7dd8137bdf4b895458df166d1e0328d9` 与 `efa6f38618ebc4a90957d7ae52c302601909d4c6`，
  tree `ee4b45355fdb09677dbe6ffab6c4dcae8b62f24b` 精确等于efa6；官方PR状态/main/commit parents与tree均已核准，源分支efa6保留。
  父会话首个普通expected-head API合并成功，无重试或自行approve；先前maincf36与pending记录为当时事实。
- 准确efa6的 [push41816157555](https://github.com/5intro/Coordica/actions/runs/41816157555) 与
  [PR41816180831](https://github.com/5intro/Coordica/actions/runs/41816180831) 六个job在attempt1全部success；
  [Code6628736705](https://github.com/5intro/Coordica/pull/38#issuecomment-6628736705) 与
  [Security6628801838](https://github.com/5intro/Coordica/pull/38#issuecomment-6628801838) 明确clear，threads/review submissions为0。
  ready后同输入复核的最终覆盖见 [coverage6629422813](https://github.com/5intro/Coordica/pull/38#issuecomment-6629422813)；明确评论结论与空review状态分开，不借旧0a结果批准efa6。
- C08目录已声明选项子集已合入，仍为partial offline；explicit-unverified路径、完整C08及真实provider/认证/stage exit均未通过。
  C04仅存储子集已合入；runtime事件接收/游标文件由另一施工会话独占，本线程未改，也不据施工声明认定源码/测试已通过。
- 合并前两MD暂存增量先保留原始补丁与全文，再通过标准Git流程整合actualmainc30并逐文件核原增量完整恢复，无冲突或源码手改。
  本文档候选相对mainc30仅ROADMAP/PROGRESS，所有其它tracked对象与605Go精确该main；quality固定实际mainc30、CI=true/官方Go PATH，另做diffcheck和本地链接核查，无额外单测。
  两处停止边界保持，不访问相关WIP/源码/日志；本地fullmcp仍blocked、真实harness未验，Sol/ultra工作要求与模型配置未改变，不以声明代替平台实测。
  无live/凭据迁移/部署/发包/赛车/dispatch/timer，中心暂停；本writer无push/PR/approve/main合并动作，checkpoint或正式文档发布由父会话协调。

## Codex 内测节点路由切片 — 2026-12-02

- 隔离 Center 显式启动参数开启节点选择，工作台给首次 Codex 实现固定配对节点。Ready 任务仍经过既有基线、批准、容量、租约和领取事务，原有无绑定任务沿用现行规则。
- 绑定任务仅授予一次实现 Run。Runner 首次启动前核对原 Run 和代次的当前许可。现有暂停、结算和人工停止确认继续作为事实来源，断线或未知停止保留原执行记录。
- 同机编译验收用合成 Codex `exec` 对端，读回同一次领取与通过两个检查的固定候选。并发归属、错节点回执和失联后不重派由 Go/SQLite 回归另验。工作台表单由 Web 测试覆盖。
- [独立样例](../examples/acceptance/README.md)记录运行方法、停用和固定版参考。Windows/macOS 双机并发、原生 app-server 接线及真实模型仍待独立验收。

### 工作台读回已停止的 Codex 内测任务

- 编译主线 `119da3c1fd86b760d770c47840d3651d934b2f33` 后，从真实浏览器新建并批准绑定任务。
  合成对端写入样例文件后等待，测试向 Runner 发送与验收超时清理相同的 SIGTERM。
  Center 持久化 `stopped` 和静止回执，清除当前 Run 并阻断任务等待人工决策。冷读回时任务页原先仍显示「执行中」。
- 工作台从同任务、同代次、同指定节点的实现 Run 显示已确认停止、正在停止或失联。
  任务阶段、暂停原因、一次领取和候选门禁继续由 Center 管理。停止回执缺失、非同一 Run 或已有固定候选时保留相应的原阶段。
- 本地 Chromium 与编译 CLI 分别验收停止和正常完成。冷启动后，停止分支显示「已停止」、一条领取、无候选，
  且原任务不可恢复派发。完成分支显示「待集成」，同一候选提交与两项已通过的 Center 检查可读回。
  两条使用合成 Codex 对端，各有独立 SQLite 与样例仓库，均未调用真实模型。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27` 的停止等待与超时测试把中断请求与终态分开。
  采用这项证据区分，Coordica 使用现有进程树静止回执，无需原生 RPC 等待器或线程重启。
  [实现](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/server/src/orchestration-v2/Adapters/CodexAdapterV2.ts#L9025-L9131) ·
  [测试](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/apps/server/src/orchestration-v2/Adapters/CodexAdapterV2.test.ts#L13552-L13608) ·
  [MIT](https://github.com/pingdotgg/t3code/blob/66cc44d75b95b76933443b6864054a5354d52c27/LICENSE)
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5` 的共享服务器关闭等待匹配的终态，
  断开连接时仍区分进程树已停止与未证实。参考其断线边界，沿用 Coordica 的单 Run 归属，不引入共享服务器或源码复制。
  [实现](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/main/codex/app-server/shared-servers/codex-shared-server-writer-stop.ts#L62-L128) ·
  [测试](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/src/main/codex/app-server/shared-servers/codex-shared-server-pool.test.ts#L485-L511) ·
  [MIT](https://github.com/stablyai/orca/blob/387ffc7012111f829e79d22b80f17fad5786cdc5/LICENSE)

## C03 — DSH 显式续接的持久账本切片（2026-12-04）

- 从 `00f6773fe6dd8b8e5b67520c2afd272ead0b6739` 复用此前未合并的本地续接实现。
  显式续接仍使用原 Task、Run、Binding 和 native ID。当前授权、同一节点、实例、工作区、
  存储及权限域、已完成的原生关闭回执和进程树退出都要匹配，才提交新的 Binding 代际并调用端口一次。
  响应未知时保留原身份和未知状态。账本目前只准入没有 Turn 事实的绑定，避免改变已有轮次读回契约。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`，MIT，T3 Tools Inc.
  `packages/provider-acp/src/server/adapter.ts` 在激活时检查能力并使用原 ID。
  `packages/effect-acp/src/client.test.ts` 对照了原 ID 和 cwd 的 load/resume 请求。
  这里沿用能力门控与固定身份，保留 DSH 独立的 resume 方法及持久停止证据。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`，MIT，Lovecast Inc.
  `src/main/acp/protocol/acp-session-setup.ts` 区分首次打开和既有 ID 的恢复。
  `src/main/acp/session/start/acp-structured-handshake-session-open.test.ts` 验证 Cursor 测试替身的
  `session/load` 与 `session/new` 区分。这里借鉴动作分离，保留明确拒绝且不换协议、不另建的语义。
  两份参考均仅用于对照，未复制源码。
- V03 分层证据为真实 SQLite 的续接授权与并发测试，以及 ACP 双进程离线夹具。
  DSH 工作台续接、真实提供方和收费模型仍未验收。现有工作台的任务恢复会配置新 Run 和工作树。
  下一步需由专用 Runner 端口验证原工作区、实例、节点和存储，并把原生关闭及实际停机事实交给账本。

## C03 — DSH 显式续接的本机 ACP 入口（2026-12-04）

- 基于已合入的 `1d090c5a1b9c9de82f2bea5b61987400f9fd8da8`，从此前的
  `11f48b5f3309323ea64df4f886af87db235f0309` 与
  `3d1d64bf730eaa202a6b30691754a79cc99ed4df` 提取本机端口和 CLI。保留 #59 的零轮次范围。
  新调用重用原配置，验证工作区物理身份、存储目录及标记、启动器和模型域。
  恢复前拒绝缺失或同路径替换，原会话必须收到原生关闭确认且旧进程树自然退出。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`，MIT，T3 Tools Inc.
  核对 `packages/provider-acp/src/server/adapter.ts` 能力门控，
  以及 `packages/effect-acp/src/client.test.ts` 的原会话 ID、cwd 和方法交换测试。
  采用精确目标，保留 DSH 专用 resume 及新代际领取。T3 的 load 优先策略留在其适配器。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`，MIT，Lovecast Inc.
  核对 `src/main/acp/protocol/acp-session-setup.ts` 与
  `src/main/acp/session/start/acp-structured-handshake-session-open.test.ts`。
  采用首次打开与续接分开，保留本地显式授权与配置身份。Orca 的认证回退与 Cursor load 不进入此路径。
  两边仅作源码对照，无代码复制。
- DSH `841f76d3c51966375ebed9b25512ebce4ac02079` 的 ACP `src/index.ts`
  对原生 ID 定点查已落盘会话并验证 cwd。上游
  `apps/cli/tests/profiles/acp/tests/control-surface.e2e.ts` 与
  `packages/acp/acp/tests/bridge.spec.ts` 提供跨进程、零回放与显式提示上下文的独立证据。
  Coordica 保留 DSH 自己的 JSONL 布局，用目录、存储标记和宿主指纹绑定同一存储。
  本机 CLI 验收只覆盖生命周期，工作台与持久轮次继续待接。

## C03/C05 — DSH 本机实验的跨代际轮次（2026-12-04）

- 跟进 `8ef663c6bda0ef7af451d66cde234ba969f628b8`，复用 #48 ACP 文本捕获、
  #59 独占恢复领取和 #60 同工作区/存储的本机接线。显式输入按代次单次领取。
  DSH 回执记录打开命令、原生会话、连接内请求 ID 和所属代次。只有当前回执已经完成，
  且有同一代次的原生关闭及进程退出证明时，原会话才能带着轮次续接。
  `runtime-session dsh results` 通过已有作用域授权只读持久回执。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`，MIT，T3 Tools Inc.
  核对 `packages/provider-acp/src/server/adapter.ts` 的能力选择和显式激活，以及
  `apps/server/src/orchestration-v2/Adapters/AcpAdapterV2.test.ts` 约 5832–5879 行的
  已知会话激活后独立发起下一轮测试。采用激活与发轮分开，保留 DSH 专用 resume 和禁止重发。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`，MIT，Lovecast Inc.
  对照 `src/main/acp/session/start/acp-structured-handshake.ts`、
  `acp-structured-handshake-session-open.test.ts` 与
  `src/main/acp/process/testing/acp-relay-item-continuation.test.ts`。
  借鉴启动通道与后续轮次分离。Orca 的 load 回放和中途附接以失序转录保护为目标，
  这里的 DSH 路径只读已关闭会话及保留自有回执，因此不引入回放和重试。
  两个参考项目的源码均未复制。
- 官方 DSH `841f76d3c51966375ebed9b25512ebce4ac02079` 的
  `packages/acp/acp/tests/bridge.spec.ts` 验证不回放及第二次请求保留首轮文本。
  本地验收按独立进程和模型收到的消息验证，不用 native ID 相等代替上下文证据。


## C03/C07 — 配对 Runner 的 DSH 只读回执（2026-12-04）

- 基于 `3c33de883bf12b9e235df29d0b06d3e31b361f0f`。现有工作台恢复重新登记 Run 和工作树，
  与本机 DSH 持久绑定尚无可信映射。新建隔离实验可显式验证并固定原配对身份。原配对 Runner
  可经回环 console 读取保存的 Binding、代次、Run 及每轮回执，逐次用 Center 核对当前节点授权。
  两代次可以共用连接内 request ID。读回依据账本中的 Binding、ordinal、代次及打开命令。
  本片没有引入远程原生控制、Center 任务派发或工作台面板。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`，MIT，T3 Tools Inc.
  `packages/provider-acp/src/server/adapter.ts` 的 `readThreadSnapshot` 以精确原生 thread 为目标，
  可对照 `apps/server/src/orchestration-v2/Adapters/AcpAdapterV2.test.ts` 的既有 ID 激活测试，
  以及 `ThreadFind.test.ts` 的不同 thread 与删除后拒绝用例。采用按原身份查询及拒绝跨作用域，
  本地回执读回不启动原生 load。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`，MIT，Lovecast Inc.
  `src/main/native-chat/agent-session-wire/publication/history/agent-session-history-page.ts` 在单一日志快照
  投影历史，相关 `testing/agent-session-history-byte-limits.test.ts` 验证有界返回。采用同快照投影与小范围元数据，
  无远程回放、补读或接管。两边未复制源码。

## C03/C07 — Center 记录 DSH 原分配与待核验 Binding（2026-12-04）

- 基于 `54206fc5eca08aa1d4c7f24768f3c855592c8b8d`。现有普通恢复会派发新 Run；
  本机 DSH 账本的 Run ID 与 Center 分配各自生成。普通 Runner 的 complete 上报可确认 Center
  进程已停止，但没有本机 Binding 的打开、关闭和持久轮次凭据。
- Owner 经 `coordica ctl --method POST --path tasks/<task>/dsh-binding-link --body-file <json>`
  提交明确的映射请求。请求固定 Task/Run 版本、最近分配代际、原节点和本机 Binding ID、版本及代次。
  只接受停止已确认、等待人工处置且当前授权仍有效的 DSH 实现 Run。结算已停止的 Run 会清空
  Task 的当前 Run 指针；仍要求保留的任务代际与指定 Run 一致。在同一事务复核授权、记录请求与审计，
  并在幂等重放及读回前复核。换 Run/节点、撤销节点、未知执行或任务权限变化时拒绝。
- Owner 从 `dsh-binding-links/<run>` 读回；原配对节点经其 Runner 监听面的
  `runs/<run>/dsh-binding-link` 读回。该记录只表达 Owner 同意进行证据关联，保持
  `pending_runner_evidence`。本机选择器由请求填写，不能佐证工作区、存储身份或停止/轮次。
  后续须在同一分配开始时由可信 Runner 将 Center 身份固定到本机账本，再用该账本验证工作区、存储和
  关闭/轮次回执。当前不产生恢复票据、派发、原生调用或工作台按钮。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`，MIT，T3 Tools Inc.
  核对 `apps/server/src/orchestration-v2/ProviderSessionTransitionPolicy.ts` 及同目录
  `ProviderSessionTransitionPolicy.test.ts`。借鉴继续会话前比较持久身份并区分缺少证明与可继续；
  T3 对兼容实例允许重启后换工作区，对不同身份允许新建交接，这条映射保持原分配，也不提供回退。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`，MIT，Lovecast Inc.
  核对 `src/main/runtime/rpc/methods/orchestration/access/restart-resumed-caller.ts` 及同目录
  `restart-resumed-caller.test.ts`。Orca 在已确认 Dispatch、pane、阶段和会话均匹配时才重映射，
  测试排除同 pane 的另一个 agent 和从未恢复的 worker。采用分配和会话分别核对的原则；
  Orca 的 pane 身份回填依赖其本地进程宿主，Center 路由不把配对身份等同于该进程证据。两边未复制源码。

## C03/C07 — 配对 Runner 从原分配推导本机 DSH 证据（2026-12-04）

- 依赖 `0357b5a6401aed3e7ede931f3aeb9062a6644018`（#63）。Linux 实验 Runner 显式传
  `--dsh-assignment` 时，使用 Runner 私有目录内现有格式的 `dsh-host.json`，其中
  `workspace` 须指向该 Runner 目录。仅运行选定回环模型、零重试及零修复的 DSH 实现分配。
  原工作区由现有 Runner 从 Center 快照创建，编译版 Runner 在同一执行入口和租约控制下使用
  本机 DSH 账本。其他分配及常规 Runner 保留原有路径。
- 新建原生会话前，账本记录实际领取的 Center Task/Run、原节点与配对范围、代次、提交、授权、
  策略和模型。记录来自 Runner 的 claim，禁止给已打开或已停止的本机 Binding 事后归属。
  原分配对应的状态目录只创建一次；重启可查旧证据，无法确认时仍保留未知。
- `coordica runtime-session dsh assignment-evidence --paired-runner-data <absolute> --run <center-run>`
  从原分配推导 Binding，通过本机账本核对实际关闭、进程退出和第一轮持久终态，再测量原工作区、
  存储、可执行文件和模型范围，复核 Center 当前分配和原会话。若同节点的合法 Binding 被错填，
  显示 `binding_link_mismatch` 并保留原请求；未匹配、已换代、已撤销或回执未知都不能形成
  执行授权。匹配也只是只读证据。本片不修改 Center 的 pending 记录，也不提供纠错写入、恢复派发或原生重放。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`，MIT，T3 Tools Inc.
  核对 `packages/provider-acp/src/server/adapter.ts` 的指定会话激活，以及
  `apps/server/src/orchestration-v2/Adapters/AcpAdapterV2.test.ts` 的持久会话 ID、只激活一次及独立发轮。
  借鉴固定原生身份并单独保留开启/轮次依据。T3 部分激活错误时允许另起连接，本片无回退创建。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`，MIT，Lovecast Inc.
  对照 `src/main/runtime/orchestration/workers/restart-resume/terminal-worker-restart-resume.ts` 及
  同目录测试中已停止 Dispatch、同 pane 中错误会话和重复认领。借鉴先核实际分配和进程归属；
  Orca 的 pane 重开与继续提示不进入此切片。两边未复制源码。

## C03/C07 — Owner 确认纠正待核验的 DSH 映射（2026-12-04）

- 原节点的配对 Runner 可通过 `runtime-session dsh assignment-evidence --stage-correction` 提交纠正建议。
  CLI 先完成本机账本、工作区、存储、原生关闭和轮次回执的已有核验，再以原分配推导 Binding。
  Center 在事务内比对原分配、活动节点凭据、当前任务与 Run 版本、停止状态和原生会话摘要。
  同一映射版本可重复读取同一建议，竞争的不同建议被拒绝。Center 依赖原 Runner 对本机事实的观测。
- Owner 读取 `dsh-binding-links/<run>`，对该资源的 `confirm-correction` 提交
  `expected_revision` 和 `correction_id`，无需再填写 Binding。仅可替换仍然有效的待核验映射；
  单一事务保留旧版、落盘新版本及审计。撤销、重分配或已失效的映射拒绝旧确认。只有在替代版
  及其分配仍然准确时才返回原幂等确认回执。替代版保持 `pending_runner_evidence`，
  没有恢复权、派发或原生请求。未来执行需要重新核验本机资源，不能消费这里的历史快照来执行。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`，MIT，T3 Tools Inc.
  阅读 `apps/server/src/orchestration-v2/ProviderSwitchService.ts` 和同目录测试中兼容与不兼容实例的
  用例。借鉴使用已有 projection 推导具体目标并区分计划与处理。T3 的释放和新建交接属于执行路径，
  本片只调整待核验选择器。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`，MIT，Lovecast Inc.
  对照 `src/main/runtime/orchestration/db/worker-dispatch/worker-restart-resume.ts` 及
  `src/main/runtime/orchestration/workers/restart-resume/terminal-worker-restart-resume.test.ts`。
  借鉴在事务内复核原 Dispatch、重复时沿用结果，以及先撤销后不能继续绑定。
  Orca 的恢复认领会驱动终端，映射确认保留为独立的无执行权限操作。两边未复制源码。

## C03/C07 — 显式授权并一次性领取配对 Runner 的 DSH 续接（2026-12-05）

- 基于 `5b14206ff1d5b7c58140bd3e0839b333847b6e34`（#64）。Linux 原配对 Runner 使用
  `coordica runtime-session dsh assignment-evidence --paired-runner-data <absolute> --run <run> --report-resume-evidence`。
  从同一账本快照读取原分配、原 Binding、关闭和持久轮次回执，重新测量本机工作区、存储与配置。
  Center 依据配对身份、当前任务与 Run 版本、代次、有效授权、已确认停止的原分配及原生会话摘要验收报告。
  Center 依赖原 Runner 对本机文件和进程事实的观测，属于项目已定义的可信主机边界。
- Owner 经 `coordica ctl --path dsh-resume-authorizations/<run>` 读证据，用 `POST` 到该资源的
  `authorize`，提交 `evidence_id` 和 `expected_link_revision`。映射纠正失效旧证据；授权后同一映射不再接受纠正。
  原 Runner 显式传 `--claim-resume-authorization` 才能领取。Center 在事务内检查同一份证据并落盘 `claim_recorded`，
  CLI 领取后重新检查配对、原工作区、存储、账本和 Center 记录。领取回执丢失可按原 Run 查询，不能重领。
  本片止于领取记录和审计，无工作台触发、原生续接、自动 prompt 或额外分配。后续执行需要在实际发出第一个 RPC 前重新验证。
- Center 若缺少原生会话交接回执，显式冲突并保留当前记录。单测覆盖已确认停止但 `SessionID` 为空。
  Runner 崩溃在本机关闭落盘后、Center completion spool 写入前的实际时间窗口仍待单独复现。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT，T3 Tools Inc.）。核对
  `packages/provider-acp/src/server/adapter.ts` 的精确原生 ID 激活和 `session/load`/`session/resume`，以及
  `apps/server/src/orchestration-v2/Adapters/AcpAdapterV2.test.ts` 的原 ID、重复激活及另行开始轮次用例。
  `apps/server/src/orchestration-v2/ProviderSwitchService.ts` 与 `ProviderSwitchService.test.ts` 对照兼容实例和不兼容交接。
  采用原生身份与轮次分开核对；保留同一分配，排除切换实例与新会话回退。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT，Lovecast Inc.）。核对
  `src/main/runtime/orchestration/db/worker-dispatch/worker-restart-resume.ts` 和
  `src/main/runtime/orchestration/workers/restart-resume/terminal-worker-restart-resume.test.ts`。
  采用在事务内验证原分配及主机资源，并测试重复认领与撤销。Orca 会继续启动 terminal worker，当前片只持久化授权与领取。
  两边仅作行为参考，未复制源码。

## C03/C07 — 原配对 Runner 显式执行 DSH 续接（2026-12-05）

- 基于 `093e900b8ef454860ccaaaa60a219f0a2b1e7dfe`（#65）。在原节点以
  `coordica runtime-session dsh assignment-resume --paired-runner-data <absolute> --run <run>`
  执行一次未消费的 Owner 授权。之前只作记录的 `claim_recorded` 无法转换为执行权。
  Center 原子记录 `resume_pending` 并阻止同一任务派出替代 Run。Runner 在原账本的一笔事务中复核
  第一轮和关闭证据，写入关联 Center 授权的本机发送意图和命令，推进同一 Binding 的原生代次。
  在原工作区和 JSONL 存储中启动新进程，并在 ACP initialize 后再次核对配对、任务和原资源，才向原原生 ID 发 `session/resume`。
- 命令只续接和正常关闭原生会话，不接收 prompt，不载入/重放历史，不换节点，不创建替代 Task/Run。
  `--status` 读取本机和 Center 回执及原轮次。受控的过早历史帧继续被拒绝，不污染原轮次。
  续接确认且收到关闭与进程退出证明后写 `resume_confirmed`。确定未发会话请求且确认本机静止时写 `resume_not_sent`。
  已发但未获可信响应写 `resume_unknown`。进程在报告前中断时可保留 `resume_pending`，冷读将未决本机命令显示为未知。
  两种未决情况保持替代 Run 围栏，不自动补发、转移或解除。工作台和配对 Runner 第二问留待后续。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT，T3 Tools Inc.）。核对
  `packages/provider-acp/src/server/adapter.ts` 的激活、能力和错误处理，以及
  `apps/server/src/orchestration-v2/Adapters/AcpAdapterV2.test.ts` 的持久 `persisted-session`、重复激活和后续显式轮次。
  采用精确原生 ID 与独立轮次操作；不采用 `session/load` 的回放或激活失败后另开进程继续。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT，Lovecast Inc.）。核对
  `src/main/runtime/orchestration/db/worker-dispatch/worker-restart-resume.ts` 的事务领取、宿主资源检查与重新绑定，
  以及 `src/main/runtime/orchestration/workers/restart-resume/terminal-worker-restart-resume.test.ts`
  的重复领取只启动一次、拒绝后不绑定和等待 agent 就绪。采用先落盘并再次核对原归属；不采用启动后代发继续提示或重送邮件。
  两边只作行为参考，未复制源码。

## C03/C07 — 工作台查看和授权原 DSH 会话（2026-12-05）

- 基于 `36b44712b2bc2261c92155cf8f0a490abd90a18e`（#66）。Owner 在任务详情的「续接原 DSH 会话」查看
  当前代次的原 Run、Runner 和 Center 续接回执。「恢复执行（新 Run）」仍使用原有任务恢复入口。
  面板只有在证据已核验且与当前任务、Run、原节点和 Binding 代次匹配时，才显示「授权一次原会话续接」。
  授权沿用 Center 对报告 ID 和映射版本的校验，无需填写标识。待核验、未确认停止、已授权、未发送、已确认关闭
  和结果未知分别展示。刷新使用 Center 实际记录。
- 现有 Runner 工作台只提供本机状态和需求接口。浏览器没有纳入 Runner 执行容量、进程和重启回收的续接命令桥，
  因此当前浏览器只记录授权和读取回执。原 Runner 的独立显式 CLI 消费该授权。已授权的面板提供预填原 Run 的命令，
  不改变现有权限、恢复和普通派发。若证据尚未建立，继续通过原分配证据和映射的既有流程核验。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT，T3 Tools Inc.）。核对
  `apps/web/src/components/chat/useComposerResume.ts`、`ComposerPrimaryActions.tsx` 和
  `ComposerPrimaryActions.browser.test.tsx` 的显式操作、禁重复和停止按钮切换用例。采用当前对象与具体动作关联，
  不复用它的空消息续轮和恢复队列。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT，Lovecast Inc.）。核对
  `src/renderer/src/components/native-chat-recovery/toast/NativeChatResumeToastHost.tsx`、
  `runs/native-chat-resume-run-view.ts`、`runs/native-chat-resume-run.test.ts` 和
  `offers/native-chat-restart-occurrence.test.ts`，关注忙时不重发、拒绝及已确认与未确认的呈现。
  采用由稳定回执驱动状态，保留在原任务详情；不采用启动时自动展示、跨会话批量重试或续接后提示。
  两边均只作行为参考。

## C03/C07 — 原配对 Runner 执行工作台 DSH 续接请求（2026-12-05）

- 基于 `5cad88198a5b47aa61cc1f0d2b058caf280d8fff`（#67）。Linux Runner 可显式启用
  `--dsh-assignment --dsh-workbench-resume`，默认关闭。Owner 授权后须另行点击「在原 Runner 续接」。
  Center 以原 Task、Run、节点、授权 ID 和映射版本记录 `resume_requested`。只有原配对 Runner、原权限和原本机证据仍有效时，
  才能执行原有的一次性领取；浏览器请求只登记，不启动进程。已有 CLI 只消费未经工作台排队的授权。
- 试点在已无普通执行或待确认普通领取的空闲 Runner 上独占执行，不经旧的「恢复执行（新 Run）」入口。
  同一 Runner 目录在 #66 的发送意图之前持久化占用记录，进程或回执未知时不自动重发。
  只有原账本证明该进程未启动或进程树已停止，才解除本机容量围栏。重启关闭试点也不能跳过未解决的本机占用。
  任务的续接结果仍以原 Run 的 Center 回执为准，`resume_pending` 与 `resume_unknown` 保持同任务替换围栏。
  此片不发送提示词、不复播历史、不换节点、不创建 Run。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT，T3 Tools Inc.）。核对
  `apps/web/src/components/chat/useComposerResume.ts`、`ComposerPrimaryActions.browser.test.tsx` 和
  `apps/server/src/orchestration-v2/ProviderTurnStartService.ts` / `.test.ts`。采用固定对象、显式激活和防止重复操作；
  不采用在续接动作中启动下一轮或发送空消息。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT，Lovecast Inc.）。核对
  `src/main/runtime/orchestration/db/worker-dispatch/worker-restart-resume.ts`、
  `src/main/runtime/orchestration/workers/restart-resume/terminal-worker-restart-resume.ts` 及同目录测试。
  采用只向原归属发放、先持久化、重复点击只观察原结果的原则；不采用启动时自动开启续接或重送邮件、继续提示。
  两边仅作行为参考，未复制源码。

## DSH 续接授权与第二轮输入（2026-12-07）

- 在编译基线 `48469e3c` 的 Owner 工作台，打开试点并显式续接后，原配对 Linux Runner 的 ACP 夹具收到一次原 ID 的 `session/resume` 和一次 `session/close`，没有收到 prompt。刷新可读同一关闭回执。此按钮只授权续接。Runner 账本在轮次预检和发送前均拒绝以这份授权开始新一轮，保留原任务、Run 和第一轮回执。
- 已有独立 Linux CLI 的显式第二问在原 Binding 的新代次、原生调用之前，把输入原始 UTF-8 字节的 SHA-256 连同序号记入 SQLite。通过 `runtime-session dsh results` 能核对是哪条输入占用了该轮。丢失原生终态仍为 unknown；重复提交相同或不同输入都不能占用同一轮。旧记录保持原样，摘要不能证明送达或代替授权。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT，T3 Tools Inc.）的 `apps/server/src/orchestration-v2/CommandReceiptStore.ts`、同目录 `Orchestrator.receipt-race.test.ts` 与 `packages/effect-acp/src/client.test.ts` 分别核对命令回执归属、竞争复用以及独立的 resume RPC。沿用按对象核对持久回执的做法；没有引入上游调度器。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT，Lovecast Inc.）的 `src/renderer/src/components/native-chat/session/structured/delivery/structured-agent-session-message-sender.ts` 及同目录同名测试区分正在发送、已确认和回执不明。采用不明时不重送；本机账本需跨进程核对，不能只用界面内存的发送状态。
- DSH `0.2.0-rc.2` 源码 `841f76d3c51966375ebed9b25512ebce4ac02079` 的 `packages/acp/acp/src/index.ts` 将 resume 与 prompt 分开。`packages/acp/acp/tests/bridge.spec.ts` 和 `apps/cli/tests/profiles/acp/tests/control-surface.e2e.ts` 覆盖原 ID 续接、无历史回放及另发 prompt。工作台发送第二问仍需 Owner 对具体输入作出独立决定，并在领取时重新核对原任务的范围、版本、资源与归属。本片未提供该授权或改变预算。以上均仅参考行为。

## DSH 工作台第二问的单次交付（2026-12-07）

- 基线为 #79 的合并提交 `cf7c2063e8949f9f84fb951d1e2d2bb0e16cc437`。在原 Linux Runner 已启用工作台续接试点、原停止证据仍有效、Owner 已授权续接且尚未请求执行时，工作台可以单独确认第二问正文。浏览器和 Center 分别计算输入原始 UTF-8 字节的 SHA-256。正文只交付给原配对 Runner；普通查询、审计和幂等回执仅保留标识或摘要。Owner 可以撤销未领取的正文，先请求或领用原续接会使未领取的登记失效。
- 原 Runner 使用 `runtime-session dsh assignment-evidence --paired-runner-data … --run … --claim-followup-input`，从本机原分配重新取证。Center 核对原 Task、Run、代次、Binding 版本、原生身份、授权范围、模型配置、目标、可用时间及独占资源；同一事务只允许一次领取。Runner 校验字节摘要和原分配后输出回执。响应丢失时只能读回领取事实，不能再次取得正文。此次领取没有执行租约，不预留或增加预算，不解除任务暂停，也不会发送 ACP prompt。下一片实际发送仍需在发送前持久绑定明确执行授权、有效资源和新的 Binding 代次。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT，T3 Tools Inc.）的 `apps/server/src/orchestration-v2/CommandPolicy.ts` 及同目录测试区分后续输入与运行状态。`CommandReceiptStore.ts` 和 `Orchestrator.receipt-race.test.ts` 核对同一命令在相互竞争的上下文中只成功一次。采用精确范围与单次消费；不采用自动转向运行中的会话。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT，Lovecast Inc.）的 `src/main/runtime/rpc/methods/orchestration/access/worker-approval-access.ts` 及同目录测试区分人员授权与配对调用者。`src/renderer/src/components/native-chat/session/structured/delivery/structured-agent-session-message-sender.ts` 及同目录测试保留回执不明的发送记录。采用独立 Owner 确认和结果不明时不重发；不引入协调者代批。两边均仅参考行为。DSH `841f76d3c51966375ebed9b25512ebce4ac02079` 的 `packages/acp/acp/src/index.ts` 和 `apps/cli/tests/profiles/acp/tests/control-surface.e2e.ts` 将 resume 和 prompt 作为独立 RPC。

## DSH 工作台第二问的限时准备回执（2026-12-07）

基线为 #80 的 `d1c0b171ac228722fbec234c94dfcd51f5e11aed`。Owner 在原任务的「续接原 DSH 会话」中授权续接后，可单独选择「让原 Runner 在一分钟内登记摘要（不发送）」。只有报告此能力且已启用试点的原 Runner 能在 Center 截止时间前领取。原「仅交付」记录不能转换为这次准备授权。

原 Runner 在已释放 Binding 的 SQLite 账本中对第二轮序号作一次性登记，核对原分配、关闭回执、工作区及存储身份、映射版本、原生会话和正文 UTF-8 SHA-256。本机记录原代次及拟用代次。Center 领取后若未收到本机登记回执，显示准备结果未知。刷新、重启及重复领取都不重新交付正文。原 Runner 可用 `runtime-session dsh assignment-resume --paired-runner-data <目录> --run <原 Run> --status` 核对本机准备回执及原轮次。

实测使用隔离 Linux、编译版 Center 和配对 Runner、Chromium 与本地 ACP 对端。成功领取和人为丢弃领取响应分别经过 Runner 重启及 Center 冷读。两个场景均保留一个原 Run 和第一轮回执，准备阶段没有原生帧。并发竞争、到期边界、撤销、换节点、错代次及旧版领取方式另有 HTTP/SQLite 回归。

**执行边界**　原 Run 已经结算；`checkDSHFollowupResources` 仅检查当时的资源。实际发送还需要同 Run 的第二轮执行资源预留、结算以及新代次开会话命令与发送意图的原子关联。准备回执不授予原生调用权。本片未运行官方 DSH 第二轮，也没有验证第二问能读到第一轮内容。

参考固定源码及测试：

- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT，T3 Tools Inc.）。`apps/server/src/orchestration-v2/CommandReceiptStore.ts`、`Orchestrator.receipt-race.test.ts`、`ProviderTurnControlService.ts` 及对应测试区分单次命令归属、取消请求与终态。采用一次赢家和明确回执，正文不支持幂等重放。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT，Lovecast Inc.）。`src/renderer/src/components/native-chat/session/structured/delivery/structured-agent-session-message-sender.ts` 及同目录 `.test.ts` 区分发出前到期及发出后无确认；这里由 Center 时限和原 Runner 的 SQLite 记录共同判定，不使用浏览器内存作为事实来源。
- DSH `841f76d3c51966375ebed9b25512ebce4ac02079`（MIT，DeepSeek）。`packages/acp/acp/src/index.ts`、`packages/acp/acp/tests/bridge.spec.ts` 与 `apps/cli/tests/profiles/acp/tests/control-surface.e2e.ts` 将 resume 与 prompt 作为不同请求。不能从同一会话 ID 或 resume 成功推断第二问已执行。实现独立编写。

## DSH 第二问的限时资源预留（2026-12-07）

基线为 #81 的 `93521fd49dff3ac54ebbae6276a9504e9d7ee8f8`。Owner 可在原任务的第二问准备回执下选择预留 1–60 秒。Center 在同一笔 SQLite 事务中核对原会话授权、输入摘要、配对节点、任务与目标的可用额度和独占资源，登记原节点的一个槽位及独立资源锁。截止时间受原准备授权限制。普通任务领取也会检查这些锁与槽位。

隔离 Linux 上，Chromium 经编译版工作台与原配对 Runner 分别验证了手动释放与到期归还。任务、项目、目标的已用秒数保持原值。重启 Runner 和 Center 后，新浏览器仍读到同一份回执。两案各保留原 Run 和原 Binding，第二问准备之后本地 ACP 对端收到零条原生请求。SQLite 回归覆盖预留与普通领取的竞争、额度不足、独占冲突、撤配、过期及重复释放。对注入的不确定原生状态，手动释放与过期处理均保留资源待核对。

预留只授权占用资源。#81 的 Runner 登记后已丢弃正文。实际发送仍需明确到具体正文的发送授权，将持久发送意图绑定到下一代 Binding，按可核验的执行回执结算。此次验收未运行官方 DSH 第二轮或模型。

- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT，T3 Tools Inc.）。`apps/server/src/orchestration-v2/ProviderTurnStartService.ts` 和同目录的 `ProviderTurnStartService.test.ts` 展示工作区租约竞争及开始新尝试前的检查。此处沿用事务内核准单一占用者的语义，继续使用 Center 的秒数记账。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT，Lovecast Inc.）。`src/main/runtime/rpc/methods/orchestration/worker/follow-up/worker-follow-up-admission.ts` 核对原运行与调用者。`src/main/runtime/agent-session/ownership/agent-session-reservation-admission.ts` 和 `src/main/runtime/rpc/orchestration/callers/retained-worker-follow-up.test.ts` 涵盖独占准入与相互竞争的后续输入。此处采用一次准入，并单独保留原任务的资源锁。两项目均仅作行为参考。

## 原配对 Linux Runner 的 DSH 第二问发送与结算（2026-12-07）

基线为 #82 合并提交 `b5ce96d1a94132c2dc09430451185261d9bc0ae1`。原配对 Linux Runner 需在原试点上另启 `--dsh-workbench-second-turn`。Owner 在原任务预留的时间内核对全文并单独确认发送。Center 只向原分配交付一次正文，工作台读回、审计与幂等回执只保留摘要和标识。两个数据库分别记录本地发送意图和 Center 准入；进程可能已经发出请求的窗口保留未知。恢复和提示词各有独立准入，原生第二问先在原 Binding 的下一代持久记录，再复核当前权限、资源与时限。

可核对的第二轮终态及同代关闭回执共同触发一次结算。结算在原任务、项目和目标的预留内计量，保留原 Run 与第一轮回执。缺少关键回执时保留原资源供人工核对。收到原生终态之前，Center 只能证明记录了发送意图。节点上的原轮次账本保存内容，普通 Center 快照不包含第二问正文。

在仅有回环的 Linux 容器中，Chromium 通过编译版工作台批准发送；配对 Runner 驱动官方 DSH 0.2.3-alpha.3，模型为本地确定性对端。成功案核对第二次模型请求中的第一轮助手标记并读回第二轮。对端已产生终态而传输刻意扣留时，冷启动仍显示结果未知，未出现第二次发送。在原生提示词准入前由 Owner 撤销时，第二问的原生请求与模型请求均为零。以上不覆盖供应商账户、用户设备或跨节点运行。

- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT，T3 Tools Inc.）。实读 `apps/server/src/orchestration-v2/CommandReceiptStore.ts`、`Orchestrator.receipt-race.test.ts`、`ProviderTurnStartService.ts` 及其同目录测试。采用事务内唯一消费、原工作区与租约检查。涉及模型副作用的输入，在回执不明时只读原记录。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT，Lovecast Inc.）。实读 `src/renderer/src/components/native-chat/session/structured/delivery/structured-agent-session-message-sender.ts` 与同目录测试，以及 `src/main/native-chat/agent-session-journal/submissions/journal-pending-submission-recovery.ts`。采用区分待发送与可能已发送的处理；配对节点凭证、限时额度和结算沿用 Coordica 自己的约束。两项目仅参考行为。
- DSH `841f76d3c51966375ebed9b25512ebce4ac02079` 的 `packages/acp/acp/src/index.ts` 与 `apps/cli/tests/profiles/acp/tests/control-surface.e2e.ts` 分别处理会话续接与提示词。Coordica 按 Binding、轮序和开启命令归属回执，允许不同连接使用相同的原生请求编号。

## 原 Runner 在第二问结束后的回执核对（2026-12-07）

基线 `dbf3633b084289f472992722c5719bfd2c294571`。在隔离 Linux 上，刻意扣住第二轮已关闭后的 Runner→Center 结算报告。原版在重启配对 Runner 后仍显示 `prompt_intent`，即使原轮账本可读到第二轮已完成和对应关闭命令，45 秒预留仍占用。

原配对 Runner 现在先在本机 SQLite 保存原始上报内容和当次计量。它逐项核对原任务、Run、配对节点、输入摘要、Binding、代次、原生请求、打开和进程关闭命令，再用原幂等键上报。重连时只读本机原轮回执与 Center 状态。Center 已有相同结算时只读确认；仍在等这份回执时只补报原报告。资源占用按 Center 既有规则结算，在原预留内分别显示上报用时和结算秒数。此流程保留原第一轮、原报告和既有权限，继续使用默认关闭的第二问试点。

项目暂停及关闭第二问发送不影响原配对 Runner 的历史回执核对。读取和补报沿用原工作台续接试点，仍逐项检查原分配；其他节点及已撤配节点不能核对。

原生终态缺失、静止未证实、身份不合，或原报告写盘前退出，都不足以重建结算。旧数据不补猜用时。Owner 在原任务回执下可展开本机只读命令，原 Runner 的 `assignment-resume --status` 会区分已核对的原报告、原分配不明、关闭未证实、第二轮终态未证实及缺少原计量报告。已入账的 `outcome_unknown` 保守保留。恢复交接不调用原生端口、不授予再次发送权限。

- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT，T3 Tools Inc.）的 `apps/server/src/orchestration-v2/CommandReceiptStore.ts` 及 `Orchestrator.receipt-race.test.ts` 将命令回执绑定到原上下文，在竞争下只接受一个结果。这里采用固定标识和同一回执重读；对模型输入不做命令重放。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT，Lovecast Inc.）的 `src/main/native-chat/agent-session-journal/submissions/journal-pending-submission-recovery.ts`，以及 `src/renderer/src/components/native-chat/session/structured/delivery/structured-agent-session-message-sender.ts` 和同目录测试区分已交接与结果未知，并保留原原因。此处使用原 Runner 的关闭证据与 Center 的有限预留，超时不能证明已停止或未发送。两项目仅参考行为。

复验使用编译版工作台、真实 Chromium、配对 Linux Runner、官方 DSH 0.2.3-alpha.3 和仅在回环监听的确定性模型。验收区分原报告到 Center 前中断、Center 已结算而 HTTP 确认丢失、原生第二轮终态本身丢失三种情况，同时检查重启前后原轮次和资源账。仅测试隔离数据，未使用模型供应商或用户设备。

### Owner 导入需求规划书

基线为 #123 的合并提交 `7945d661feda34209dca3cf4dfd8d2cc2ca18674`。在「新需求」或「需求池 → 记录需求」选择一个 UTF-8 的 `.txt` 或 `.md` 文件，原件最多 64 KiB。选择时只做本地预览。保存前可以独立编辑标题和正文。导入只记录需求，已有目标也不会因文件导入而自动排队。手工新建需求保留原行为。

- Owner 保存时，Center 在同一事务中写入需求 v1、独立原件、审计和幂等回执。响应未确认时可在原页按原输入重试。刷新后先查需求池，浏览器不额外保存文件草稿。
- 需求详情可展开「核对规划书原件」。下载按原始字节校验 SHA-256，保留 BOM、换行与末尾空白。附件不进入普通快照或导出。备份包含原件，按项目私有数据保存。
- 访谈沿用明确选中的需求正文与内容版本。修订后原件仍关联 v1，旧选择和旧确认都需重新核对。文件摘要和访谈来源摘要用途不同。

参考实现仅用于设计对照，未复制源码。

- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT，T3 Tools Inc.）的 `apps/server/src/attachmentStore{,.test}.ts` 和 `apps/web/src/components/chat/composerAttachmentReferences{,.test}.ts` 核对原草稿与提交身份。沿用本项目的幂等键与需求 ID，不引入聊天附件队列。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT，Lovecast Inc.）的 `src/main/native-chat/agent-session-attachments/agent-session-attachment-text-read.ts` 和 `src/shared/agent-session/agent-session-attachment-paged-read.test.ts` 检查读取上限和快照一致性。小文件在 SQLite 中一次保存并复核，不通过文件路径或分片读取。

隔离 Linux 编译版的 Chromium 验收使用合成中文样例。三次导入和一次丢回执后的手动重试只生成三条需求。重启后从新浏览器核对历史 v1 与三份原件的字节。访谈使用本地确定性替身，修订后的旧选择和旧确认均返回版本冲突。未产生任务、Run 或候选。

### Owner 审阅文档补充提案

基线为 #124 的合并提交 `deeebc2d7f700654f97d92defa06b4214d18487b`。现有执行约定仍只读。文档页有提案时，Owner 可以查阅正文、理由、影响和精确来源，采纳后追加一版独立文档补充，退回只记录决定。需求修订、撤回、授权或基线变化、补充版本前进均要求重新核对。未收到应答时先刷新提案查看原决定，不自动重发。

- 只有 Center 内部的普通规划执行能获得一次性委托。交付前后复核已准入目标、规划运行、代次、尝试序号、时限、项目作用域和来源。整理端只接收 #115 的一条完整需求。只有成功结算且确认进程结束的评估才能给出可审阅提案。未接入生产 Docs Agent，未开放生成接口。
- 回归入口为 `python3 scripts/test-go.py -- -race -run '^TestDocument' ./internal/app ./internal/httpapi` 与 `npm --prefix web test -- src/features/DocumentProposals.test.tsx`。SQLite 用例核对在途任务、Run、预算和执行基线不变。断网 Linux 桌面 Chromium 在编译版 Center 上核对失效 v1、退回、采纳、丢应答和重启读回。提案由可信测试适配器和确定性子进程生成。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT，T3 Tools Inc.）的 `apps/web/src/components/chat/ProposedPlanCard.tsx` 与 `ProposedPlanCard.browser.test.tsx` 使用提交中的重复 Enter 保护。本项目保留显式操作，决定写入 Center 回执，不向工作区写文件。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT，Lovecast Inc.）的 `src/renderer/src/components/right-sidebar/source-control/sync/use-git-history-commit-actions.ts` 与同目录 `.test.tsx` 覆盖切换工作区后迟到响应的处理。本项目按连接、项目与原提案核对结果，不引入分支操作。两项均为设计对照，未复制源代码。

### 由 Leader 按一条需求生成待审提案

基于 #125 合并提交 `2dfb09e17a44fd70d7b5de6cfbbd89e647c83cea`。在「文档」选择已准入目标内的活动需求，核对版本后点「生成补充提案」。Owner 的显式请求占用一次现有 Leader 规划额度。回执未确认先刷新核对，系统不自动重发。收到待审提案后仍需另行决定。

- 独立规划用途固定项目作用域、目标授权、执行约定、已选需求修订与摘要、文档补充版本和 Leader 配置。启用与否不依赖自动派发。应用只把单条完整来源交给原 Leader，要求工具具备注册的只读模式。注册能力不证明系统隔离，仍遵循 [SECURITY.md](../SECURITY.md) 的可信主机边界。
- 只在原运行及时返回、启动和停止证据完整且授权仍有效时，用进程内确定性整理器校验原文摘录。待审提案和结算原子提交，不使用普通规划答复、不生成任务、不触发第二个模型。未接入独立在线 Docs Agent。
- 使用 `python3 scripts/test-go.py -- -race -run '^TestDocument' ./internal/app ./internal/httpapi ./cmd/coordica` 与 `npm --prefix web test -- src/features/DocumentGeneration.test.tsx` 回归。Linux 断网编译版桌面验收使用本地 Codex 协议替身，验证一条需求第 512 字之后的摘录、生成应答丢失和重启核对。另用 SQLite 验证原在途任务和运行未改变。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT，T3 Tools Inc.）的 `packages/client-runtime/src/operations/commands.ts`、`apps/server/src/orchestration-v2/Orchestrator.ts` 与同目录 `Orchestrator.control-reads.test.ts` 分开传递来源与消息，并回查权威记录。本项目不以消息授权或自动完成原计划。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT，Lovecast Inc.）的 `src/main/runtime/orchestration/db/worker-dispatch/worker-dispatch-authority.ts` 与 `db/dispatch-context/db-task-dispatch-races.test.ts` 在事务内核对原派发与竞争。这里沿用 Center 既有运行与代次，不另发长期凭据。均仅参考设计，未复制代码。

### D04 / C06 仅离线的 Codex 单命令答复试点

基于 #126 合并提交 `60b83fd00bc2be2cb1dab22c91628901c89b2c71`。专用实验连接要求原生明确回报人工审批、指定策略和关闭网络的只读沙盒。只允许首轮内对一条完整命令明确选择一次。回复前记录决定、审计与 outbox，按原进程、连接、类型化请求 ID、轮次、Run、绑定代次和现行授权核对。没有工具执行证明时保留未知。普通 exec、工作台与配对 Runner 均未接入，真实 Owner 身份桥接和官方进程验收仍待完成。[复验与限制](../internal/runtime/README.md#single-command-review-trial)。

- Codex 0.163.0 `83086188ae0614bd882818ff1aa23f3194962012` 的 `codex-rs/app-server-protocol/src/protocol/v2/item.rs` 和 `codex-rs/protocol/src/approvals.rs` 区分请求类型和可选决定。普通命令不保证同时提供允许和拒绝，只有允许与取消时不答复。合成帧只证明显式提供两项时的处理，未执行命令或调用模型。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT，T3 Tools Inc.）的 `apps/server/src/orchestration-v2/Adapters/CodexAdapterV2.ts`、同名 `.test.ts` 和 `packages/effect-codex-app-server/src/protocol.test.ts` 支持逐轮固定配置及区分类型化请求。这里不继承会话级许可。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT，Lovecast Inc.）的 `src/main/codex/structured/threads/codex-structured-thread-open.ts`、同目录 `codex-reported-permission-mode.test.ts`、`structured/prompts/codex-structured-prompt-ownership.ts` 与 `src/main/daemon/provider-relay/testing/provider-relay-pending-requests.test.ts` 对照了生效配置与答复归属复查。这里不恢复已断开的回调。两项均仅参考设计，未复制代码。

### D04 / C06 工作台只读核对命令审批记录

基于 #127 合并提交 `529d1e4eb07eb920421c82a1040bd1d80b89dcf3`。本机 Owner 在「设置 → 审计记录」按精确请求编号读取本中心已有的脱敏事件。相同主体的一次请求只能对应一条决定入账或过期事件。仅有请求时不能推断仍可回答。决定方向、命令正文、原生 ID、目录和授权均不从私有账本读取。参见[读回边界](../internal/runtime/README.md#owner-audit-readback)。

- 生产配对 Runner 仍走普通 exec，Center 的 Owner 身份没有 runtime 的 `command.review` 授权。继续保留独立权限域。无答复按钮、决定写口、跨库扫描或自动重发。
- 回归入口为 `python3 scripts/test-go.py -- -race -run '^TestCommandReviewAudit' ./internal/httpapi` 和 `npm --prefix web test -- src/features/CommandReviewAudit.test.tsx src/features/ProjectDocuments.test.tsx`。另用临时测试宿主让 #127 合成对端和编译版 Center 共用隔离 SQLite，核对决定入账、轮次终态丢失和请求过期。该接线仅用于离线验证。
- T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT，T3 Tools Inc.）的 `apps/server/src/auth/RpcAuthorization.ts`、`apps/web/src/components/chat/usePendingThreadRequests.ts`、`MessagesTimeline.browser.test.tsx` 区分读与操作权限、原连接失效后的历史。这里不授予通用操作权限或重建答复通道。
- Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT，Lovecast Inc.）的 `src/main/runtime/rpc/methods/orchestration/access/worker-approval-access.ts` 和同目录 `.test.ts`、`src/main/native-chat/agent-session-journal/writing/command-receipt-prompt-answer.ts` 对照了受信调用身份与原始回执。这里不沿用配对设备或协调者代答，也不在审计中暴露选择内容。两者均只借鉴设计。

### Runner 提交回执与原文重试

在 `f5d1723465e97407572f431969e15bf704b96333` 上，浏览器收到成功状态却缺少有效回执时可能先清掉重试键。现在先核对提交时的节点、原文和创建回执，再结束本次提交。同一页内按节点和原请求保留未确认的键，仅由用户手动重试。重新加载后先核对本机历史，内存键不会跨页保存。回执未回显幂等键，不能单凭同名同文证明两次独立提交为同一次。

- 复验入口为 `npm --prefix web test -- src/api/localClient.test.ts src/features/RunnerWorkspace.test.tsx src/api/client.test.ts`。另用编译版 Center、配对 Runner 和 Chromium，在中心保存后只替换首次浏览器回执，覆盖空对象、错节点、同名异正文。三次手动原文重试均读回原 ID，冷读共三条需求，无任务、Run 或候选。
- 对照 T3 Code `66cc44d75b95b76933443b6864054a5354d52c27`（MIT）的 `apps/server/src/orchestration-v2/CommandReceiptStore.ts`、`Orchestrator.receipt-race.test.ts` 与 Orca ADE `387ffc7012111f829e79d22b80f17fad5786cdc5`（MIT）的 `src/shared/agent-session/requests/structured-agent-session-send-evidence.ts`、`src/renderer/src/components/native-chat/session/structured/delivery/structured-agent-session-message-sender.test.ts`。借鉴按归属核对和保留未确认状态，不引入日志游标、自动补发或额外存储。未复制代码。

### Owner 首页的工作摘要与执行证据

基于 `48157b801a59db2694fecddb12cf0278cd2bbba5`，首页在四池之外展示目标、可核对的项目约定、任务完成度和最近一条可定位的 Runner 回执。待处理项与执行记录分区。项目内没有任务时不显示百分比。

- 完成度沿用已集成和验证完成的任务数，分母排除已取消任务。回执按快照内 `run.completed` 的序号选取，入账时间与 Run 状态分列，目标是原 Run。缺失对应记录时不跳到同任务的其他运行。
- 只计已登记节点。Center 和未匹配的运行保留证据，配置并发数不代表可用容量。读取失败时保留上次快照、停止未确认和原记录入口。保持原有四池、缩放、待办和权限边界，不改派发。
- 可在 `web` 下运行 `npm test -- src/features/Overview.test.tsx src/features/OverviewHighlights.test.tsx src/features/MaterialWorkbench.test.tsx`。隔离 Chromium 复验用临时 Center 的空项目和草稿，再用合成快照对照两台登记节点、中心执行、未匹配的运行及刷新失败与恢复。未连接实际团队设备或模型。
- 对照 T3 Code（MIT）`66cc44d75b95b76933443b6864054a5354d52c27` 的 `apps/web/src/components/Sidebar.logic.ts`、`Sidebar.logic.test.ts`，保留优先处理人工请求的层级，不把排队等同于运行。
- 对照 Orca ADE（MIT）`387ffc7012111f829e79d22b80f17fad5786cdc5` 下 `src/renderer/src/components/` 的 `dashboard/board/agent-board-projection.ts`、`dashboard-popout/snapshot/dashboard-agent-status-patch.ts` 和 `tab-bar/terminal-tabs/use-terminal-tab-activity.performance.test.ts`。采用精确标识关联活动，沿用本项目的待核对语义和四池导航，不移植终端看板或推断主机空闲。

### 首页按主机查看其余活动

基线 `7caad056b4fd261b4abcc7d4889fdb2b037ed7d8`。在 Agent 管理筛选 Windows，回到首页点击 Mac 的第三项入口会回到 Windows 筛选。编译版 Chromium 在 1440×900 和 1920×1080 均复现。仅领取的记录在 Agent 管理也误显为运行中。

- 首页按节点就地展开两项以外的活动，沿用原 Run 详情和管理页筛选。Agent 管理与首页共用活动上报判断，运行预览及关联项沿用运行详情的证据规则。不改快照、调度或权限。
- 在 `web` 运行 `npm test -- src/features/Overview.test.tsx src/features/Management.test.tsx`。隔离 Chromium 用合成快照检查两个登记节点、Center、本机未上报活动、停止未确认和失联。键盘可定位 Mac 第三条原 Run，返回管理页仍是 Windows 筛选，导航没有写请求。未连真实设备或模型。
- 参考 T3 Code（MIT）`66cc44d75b95b76933443b6864054a5354d52c27` 的 `apps/web/src/components/Sidebar.tsx`、`Sidebar.logic.ts` 和 `Sidebar.logic.test.ts`，借鉴按组展开，不引入会话导航或把排队当作执行。
- 参考 Orca ADE（MIT）`387ffc7012111f829e79d22b80f17fad5786cdc5` 的 `src/renderer/src/components/` 下 `dashboard/board/agent-board-projection.ts`、`dashboard-popout/snapshot/dashboard-agent-status-patch.ts` 与 `tab-bar/terminal-tabs/use-terminal-tab-activity.performance.test.ts`，用稳定身份区分同名活动，不从终端文本推断状态。未移植代码。

### 分节点与中心共用工作台

- 共用页头、内容区、页脚、概览组件和 Dock。分节点仅显示本机活动、提交需求、执行记录、工具与诊断。中心记录的领取时间和用量不作进程起止时间，失联时显示上次快照，缺少静止回执的记录保留在首页。切页保留同节点草稿和回执，换节点清空。
- 在 `web` 运行 `npm test -- src/features/RunnerWorkspace.test.tsx src/App.test.tsx`。编译版隔离 Linux Chromium 核对本机配对、切页、原回执、一次提交、领取、上报活动、完成静止记录和断线。第二组将中心与分节点放在独立网络空间中，经 HTTPS 配对和一次提交，刷新读回原 ID，未出现同机管理入口。执行使用本地替身，不含真人设备或模型服务。
- 参考 T3 Code（MIT）`66cc44d75b95b76933443b6864054a5354d52c27` 的 `apps/web/src/components/` 下 `AppSidebarLayout.tsx`、`AppSidebarLayout.browser.test.tsx`、`Sidebar.logic.ts` 与 `Sidebar.logic.test.ts`，共用框架并区分过时状态，保留本机领取与执行证据的区别。
- 参考 Orca ADE（MIT）`387ffc7012111f829e79d22b80f17fad5786cdc5` 的 `src/renderer/src/` 下 `app-shell/AppWorkspaceShell.tsx`、`app-shell/chrome/AppShellLeftColumn.tsx` 及同名测试、`components/app-rail/app-rail-navigation.ts` 和 `app-rail-navigation.activity.test.ts`，保留切页时的表单，按实际视图标出当前位置。不引入 Electron 导航或自动重配。未移植代码。

### 分布式团队的出站中继

- 单独的 `coordica-relay` 以 IP 或域名初始化，接入文件按角色独立交付。Center 和 Runner 都主动连接，沿用 Runner HTTPS、Owner 一次性配对、节点及 Run 回执。中继限定登记身份和通道，不指定目标，不转发管理控制台，不缓存业务消息。原直连和固定试用版不变。
- 首版用于新建的前台实例。参考 [中继部署](../examples/relay/README.md)与[两端配对](../examples/acceptance/RELAY-CLIENTS.md)。在临时、相互隔离的两个 Linux 网络中由中继连接两端，未映射宿主端口。编译版 Chromium 首次生成接入配置、提需求各一次，重启两端后核对原节点、内层证书、新心跳及原需求。提交本身未创建任务。
- 单文件接入的独立演练中，Owner 在 Chromium 生成邀请，Runner 提交需求，Owner 批准。样例项目、目标和草稿通过 Owner API 准备。本地合成工具执行期间停中继约 10 秒，断线时原进程仍在且无候选。重连后原 Run 续约，实施只领取一次，只有一份候选，两项检查通过。重启后新浏览器按原 ID 读回，未新增领取。
- 联验后补充 CLI 损坏登记、过期内层证书和增发时的已撤销证书回归。未部署公网、未调用真实模型、未验证实体 Windows 或 macOS 节点。可用 `go test -race ./internal/relay ./cmd/coordica-relay` 和 `go test -race -run '^TestRelayCLI' ./cmd/coordica` 复验本地传输与 CLI。
- 参考 T3 Code（MIT）`66cc44d75b95b76933443b6864054a5354d52c27` 的 `apps/server/src/cloud/managedTunnelStartup.ts`、`infra/relay/src/environments/ManagedTunnelLimits.ts` 及同名测试，借鉴有界会合与重连，未引入云账户或托管控制面。
- 参考 Orca ADE（MIT）`387ffc7012111f829e79d22b80f17fad5786cdc5` 的 `cloud/apps/relay-edge/src/splice-relay.ts`、`test/harness-mvp-object.ts` 与连接收尾测试，借鉴固定角色配对，不复用移动端令牌交换或消息重放。未移植参考代码。使用 `github.com/coder/websocket` 作为 WSS 传输，许可证随仓库保留。
- 审查后将 TLS 握手与登记中的连接按来源及总量限流。通过双向 TLS、登记和角色校验后分别使用 Center 和 Runner 的通道额度。覆盖地址归一、额度回收、错误角色拒绝及两个角色互不占用保留名额，重跑中继和配对 CLI 竞态测试。
- 握手等待区达到上限时，向占用较少的来源让出机会，仅置换占用最多来源的最早待核验连接。内存连接回归核对新来源准入、已登记连接不受影响、被置换连接不能在迟到时转入活动区。此措施不替代公网基础设施的流量防护。
- 共享出口的节点也能在来源限额已满时回收自己的待核验连接。优先保留开始 TLS 协商的连接，ClientHello 不授予权限。两对客户端同时启动时原 16 个待核验名额会先被两台 Center 各自的 8 条通道占满，按两组正常并发调整为 24 个，服务总量仍为 96。IPv4 共享出口、IPv6 同网段、池满准入和双组大响应定向竞态回归连续四次通过。

### 2027-01-01 P1-12 / P2-10 （Windows 优先，开发候选）
- 复用现有 Decision、Run、Candidate、节点交付记录与审计；没有新增阻断状态机。Leader 结构化决策及相同问题的版本化合并处理；操作必须保持各来源授权不变。
- 统一执行历史为已有证据的只读投影；旧记录保留，不重新执行，不扩大 Runner 日志权限。界面过滤与独立验收/合并语义见使用说明。
- 参考 T3 Code 固定 f5923bd 的 PendingUserInputCard 与 Orca ADE 固定 4804877 的 MobileNativeChatQuestion：稳定请求身份、选项与确认分离、查看/折叠不产生修改。未引入依赖。
- 本次 Windows 实机兼容性、合并与签名发布需在精确候选通过 CI、正常合并后另行核验，当前不宣称已发布或真实团队验收。

### 2027-01-02 Windows 自动化推进闭环（候选）
- 根因回归先失败：已授权持续规划被批次逻辑刻意排除自动批准；固定审查领取前被无关待开发项的远端 Git 退避阻断；显式原范围产品缺陷因恢复提示被送入额外 Leader 评估。复用现有任务审批、固定候选和单次幂等领取。
- 原份额、原主机、已验收前置依赖绑定后才执行独立授权的 Leader 审批；不自动批准旧草稿或修改授权。固定审查事务优先，不合资格时回到原领取逻辑；原范围结构化产品缺陷只用旧返修额度和固定候选，仍需重新验证复审。范围不明、缺证据和耗尽仍保留诊断。
- 参考 T3 Code f5923bd 的 QueuedRunOrder.ts（不同队列不能互相阻塞）及 Orca ADE 4804877 的 worker-task-queue-wake.ts（提交后核对真实工作）。沿用本项目持久化事件及事务，不复制参考代码。
- Linux 合成项目和真实临时 Git 工作区对应回归已通过；更多竞态、Windows 原生执行和签名更新待核对，不使用在线模型或云端 Codex。
