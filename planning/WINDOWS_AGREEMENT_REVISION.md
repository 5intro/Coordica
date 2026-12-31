# Windows P1 增量：项目约定修订与 Leader 初始化回归

基线：200b38c6dc5916766a5ab27b949113f4b58e862d。Owner 入口为项目准备，而非再次发起 Leader 初始化。修订仅允许文本约定，保留现有有效检查、允许目录和受保护路径；若需变更这些强制执行边界仍需原有显式政策路径。界面展示变更字段的前后文本、修订原因，明确确认后提交旧 version + digest 与完整新文本。Server 检查 Owner、当前精确已确认基线、静止/暂停、原操作停止及非空文本字段。新摘要覆盖独立修订来源，原分析对象不改写；每个版本存入现有初始化基线历史，可在 Owner 历史入口读回。未完成任务回到未授权草案，完成历史与既有 Run 不改写。

以 P1/P2 已有 Leader 沙箱校验、诊断、明确超时重试为基础，不重复实现。参考固定源码 T3 Code 66cc44d75b95b76933443b6864054a5354d52c27（apps/server/src/orchestration-v2/Adapters/CodexAdapterV2.ts，CODEX_STOP_CONFIRM_TIMEOUT_MS）与 Orca ADE 387ffc7012111f829e79d22b80f17fad5786cdc5（src/main/codex/app-server/shared-servers/codex-shared-server-writer-stop.ts，TURN_STOP_PROOF_MS）。两者把请求停止与终态证据分离；这里沿用 Coordica 本机进程树确认门禁，不复制外部源码或协议。

验证采用合成 SQLite、合成源代码快照和无模型费用的本地协议夹具。Linux 本地通过的测试不能作为 Windows 真机沙箱认证。Windows 专属夹具覆盖支持的两种沙箱模式、中文带空格的较长工作目录和实际参数传送；需 Windows CI 或独立测试节点执行。真实 Windows Codex 安装、D 盘首次安装以及升级前后的原用户项目均未在本切片修改或验收。
