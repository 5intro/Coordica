# P1-24 固定 PR 文件预览（Center Owner，只读补充）

基线 #165，添加独立 GET 文件预览，不改变原 PR 观察协议、Runner 领取或审查任务。

* 在审查池 PR 卡当前 Center 观察内选一个变更文件，按需读取，不自动把源码/补丁送给 Agent。需要当前未暂停项目、启用巡检、完整当前 Head/Base、卡版本和项目保护规则；过期版本或失败证据不返回内容。
* `GET /api/v1/pr-inspection/{id}/file?path=&head=&base=&version=` 仅本机 Owner listener，采用 no-store；不开放 Runner 网络，也不持久保存源文、diff、凭据或模型提示。
* 同一固定 GitHub 仓库使用 GET：核验数字仓库 ID、PR 号、Head/Base、状态、草稿与两次读取间更新时间；PR 文件列表总数、分页和无重复路径；补丁必须不超 128 KiB、全部 unified diff hunk 行数及总 additions/deletions 匹配。截断、缺失、二进制分别提示，无部分文本当完整差异。GitHub 的 PR 文件差异按其 **merge-base** 语义，不能冒充 Base SHA 到 Head 的逐文件两树差异。
* 源文件检查 Git commit/tree/blob 一致，逐层精确路径匹配、tree 非截断；只允许普通 100644/100755 blob，验证实际字节 SHA-1、size、UTF-8 和大小上限。拒绝 symlink/submodule、敏感/保护路径、跨仓库 fork 源码；删除的文件明确无 Head 源码。重命名前后的路径都验证，避免借 rename 透露敏感材料。
* 原始文件及 PR diff 链接固定到合法 GitHub 位置。正文仅 Owner 临时显示，转义为纯文本、按可识别的代理和凭据、PAT、密钥块、路径等脱敏；不能保证识别所有秘密，脱敏视图不得当作原 blob 或可应用补丁。检测实际本机 token 时拒绝返回该段。没有任何远端写操作。
* GitHub REST GET 行内 comment/reply 元数据没有可信 resolved/reopened 状态，本阶段继续标记 **未知/未核验**；历史评论缺失、新 Head、reply、线程消失、APPROVED 都不表示外部意见解决。需后续独立授权官方读取支持，不能伪造或猜测状态。
* 此补充不实现自动审查、正式批准、自动返修或合并；真实 Windows 双机运行及 GitHub 实机读取未在本轮验证。

隔离验收：GET-only fixture 固定 Head/Base、真实 blob hash、PR 中途移动、分页数量不符、截断 hunk、重命名触保护目录、symlink、blob 摘要错配；Owner 非当前/非列表/受保护/非 Owner 禁止、本地策略变化后拒绝旧结果、敏感片段脱敏。前端失效/延迟响应拒绝以及不显示截断 payload。
