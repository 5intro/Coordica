# 独立双机验收项目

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
