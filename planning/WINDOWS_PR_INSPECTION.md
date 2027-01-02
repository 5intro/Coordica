# P1-24 PR 巡检第一阶段（Center 原生，只读）

## 复现基线与设计参考
* 基线 2b0f24c5（#159 已合入）。既有 `internal/github.Client.Inspect` 只适用于管理分支 `coordica/task_*` 和固定候选，`pullRequestBinding` 以任务 ID 为键；不具备普通 PR 发现入口。
* t3code `apps/mobile-nitro/src/state/pullRequestObservations.ts`：稳定主机/仓库/编号键，迟到观察不能反转新状态。Orca ADE `mobile/src/source-control/review/github-operations/github-pr-read-operations.ts`：把读取错误与合法空结果分离。仅参考职责划分，不复制代码。

## 使用
1. Center 使用既有本机 `--github-repository owner/name --github-token-file <private absolute file>` 设置 GitHub 适配器；项目 `RepositoryURL` 必须是同一个 HTTPS GitHub 仓库。使用最小只读权限的访问凭据即可读取巡检材料，不要求启用 GitHub 发布模式。
2. Center 审查池打开“项目 PR 巡检（只读观测）”，设置周期 60–3600 秒，显式启用。巡检只在客户端运行且项目未暂停时发生；“立即检查”触发下一次本机周期，网络失败退避期间不可跳过退避。
3. 发现仓库稳定数字 ID + PR 编号的唯一主卡。普通、草稿和历史 PR 可见。点开详情检查当前/被审 head 和 base、文件、检查、正式评审事件、行内线程（按稳定 reply ID 分组）和相关评论原文链接。旧证据明确标记为旧提交；收到新的完整批次才写入，失败保留原记录。只观测不授予审批或执行。
4. Owner 可明确关联主责节点、可选原任务、原因；任务已定向时必须匹配原节点。只修改观察归属，不调整任何任务授权、发布策略、分支或运行。原归属按 SQLite 历史保留。重复请求按已有版本+幂等规则处理。

## 设计边界
* 独立 `PRInspection` worker 使用 GET-only adapter，集成/发布 worker 不依赖此结果。仓库 ID 不匹配、读取失败、采集时 head/base/state/draft/updated_at 变化等均拒绝混合同轮证据。
* REST 分页上限 5 页（每页 100）；超界明确 `pagination_incomplete`，不显示为零。每轮清单成功后以 PR 编号轮询最多三张卡的详细证据，其他卡明确显示尚未读取；这不是全部审查的承诺。线程解决/重新开启状态 REST 未核验，因此始终标为未知，不自动关闭任何意见。
* 不采集远端评论正文、差异正文、输出文本或凭据；仅保存 ID、状态、sha、时间、路径、行号、构造的 GitHub 原文链接。PR 标题只作为 UI 文本，不作为 Agent 指令。无 @codex 调用、授权扩展、PR 写入、合并或线程解决。
* 本阶段未实现可信云端报告的通用自动归类、Runner 本机独立轮询/持久事件上报、人工审查请求、独立 Agent 审查、原机定向返修、发布策略迁移；现有候选审查和交付流程仍照旧。未进行真实 Windows 双机或真实 GitHub 写入测试。不能将本阶段计为完整 P1-24 验收。
* 可回退旧版：新记录种类使用既有 SQLite records 表与 schema，不改原任务、候选、节点或现有授权；旧客户端不会读新记录。禁用巡检保留所有观察历史，网络 Runner 接口未改；新 Center 能继续和旧 Runner 配对。

## API（Owner 本地管理接口，不对 Runner 网络监听开放）
- GET /api/v1/pr-inspection
- POST /api/v1/pr-inspection/settings: expected_version、enabled、interval_seconds。
- POST /api/v1/pr-inspection/check: expected_version。
- GET /api/v1/pr-inspection/{card_id}?round_before=&binding_before= （历史分页，为空从最新开始）
- POST /api/v1/pr-inspection/{card_id}/bind: expected_version、node_id、可选 task_id、reason。
所有写操作需 Idempotency-Key；只有本机 Owner 可操作。

## 后续双端接入设计（未实施）
* 在已认证 presence 响应中可协商独立可选头（旧 Center 或 Runner 无需修改），Runner 从新授权 GET 端点读取仅明确归属原节点的卡和仓库稳定身份。项目启用/未暂停、未撤权节点、当前配置和卡绑定版本均需检查。
* Runner 使用自身本机凭据读取固定仓库、PR、head/base。在持久私有 outbox 保存 repo ID、PR、卡和配置版本、绑定版本、观测摘要与来源本机节点 ID。恢复时与当前授权核对；只有收到与摘要匹配的 Center 回执才删除原事件。版本冲突保留旧证据不进入当前结论。
* Center 以 repo ID+PR number+证据身份/稳定事件 ID 幂等保存 Runner 只读观察，不直接覆盖 Center 已核验记录，不将 Runner 上报主张视为 GitHub 批准。节点只能查看自身明确归属的 PR；撤权立即阻断读写。断线重试不自动发模型调用。
* 后续复用已有固定候选、任务授权、原节点和审查额度控制，验证完整 PR 原始输入、current head/base、可信独立身份、正式批准及检查门槛后另行授权审查和返修；本阶段不存在创建 Run 的行为。

## 对应隔离测试
* Go httptest：只 GET、普通/草稿发现、身份/分页/限流错误、同轮提交变化拒绝、稳定行内 reply 分组、原文/输出不进入记录。
* SQLite：重复读取/绑定去重、拒绝错误归属、旧提交证据不成为当前、失败退避、重启保留、暂停不访问网络，不创建任务或运行。
* Owner API：Runner listener 不开放管理路线，节点无管理权限。
* 前端：明确 opt-in；当前/旧提交提示、观察归属操作；候选池原有回归。
