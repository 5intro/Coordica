# 两个 Runner 的试用入门

**装哪一版？** 团队试用仍用 `54206fc5eca08aa1d4c7f24768f3c855592c8b8d`。按[固定源码安装说明](../../README.md#codex-团队试用的固定源码)构建，每台机器分别记录源码 SHA、平台、实际运行的二进制及其 SHA-256。Linux 离线首单可直接用[已有脚本](README.md#同机离线-center-和-runner-基准)。工作台手工首单时，样例默认 dsh；Owner 须在批准前显式选 Codex，核对节点、模型、effort、允许路径和验收条件，设重试和返修均为零。

**首装遇到问题**

| 现象 | 接下来做什么 |
|---|---|
| 构建时找不到 Vite 或 TypeScript | 如果 npm 安装时省略了开发依赖，在仓库根目录执行 `npm --prefix web ci --include=dev`，再执行 `npm --prefix web run build`。 |
| 第二个 Runner 在线，但打开的页面属于第一个节点 | 查看第二个 Runner 的启动输出。出现 `Runner console unavailable; execution continues` 时，保留它原来的 `--data` 目录，单独重启它并加 `--console-listen 127.0.0.1:8082`（先确认端口空闲）。从 `Runner console ready` 打印的地址进入，核对原 Node ID 后再提交。 |
| Windows 能探测 Codex 版本，批准前仍不确定能否启动 | 用运行 Runner 的 Windows 用户核对配对时指定或发现的实际可执行路径和扩展名。固定试用版的 `.cmd/.bat` 与显式 effort 组合会在启动前失败。若已有经核实的原生 EXE，可在新隔离配对时用 `--tool-executable "codex=C:\实际目录\codex.exe"` 明确选择。工作区命令和审批另需验证。 |

**离线复跑一项断线故障。** 在包含本页和新用例的源码根目录运行下列命令，先备好 Go、Git、Python 及项目依赖。旧试用提交不含此用例，保留原试用安装即可。

```sh
python3 scripts/test-go.py -- -count=1 -v -run "^TestTeamRunnerRecoversReceiptWhilePeerCompletes$" ./internal/runner
```

Windows 可将 `python3` 换成 `py -3`。成功输出须出现 `--- PASS: TestTeamRunnerRecoversReceiptWhilePeerCompletes`。用例在进程内复用 Center、SQLite、Git 和两个独立 Runner 的回执处理，执行器写入不同的样例文件，无需模型账号。它截住 A 已落盘的完成请求，让 B 完成，再重开原 A。断言包括 A 在交付前零候选、B 的候选不变、A 用相同正文和幂等键交回同一 Run/代次；两节点各只执行、上传、领取一次，各有一份候选。

**实机要看哪些证据？** 两台 Runner 各设容量 1、使用独立数据目录，在同一隔离项目领取两项允许路径互不重叠的任务。

1. 核对各任务的 Task、Run、代次、Node 和一次领取。Owner 指定节点看 `run.claimed` 的 `owner_selected_runner`；普通领取只记录实际领取节点。Center 的批准→领取、Runner 的分配→进程启动各用本机时钟。
2. 领取→完成还包含工作区准备和结果上传。要证明**进程同时存活**，用同步点保持两个合成执行进程存活，观察器核对各自的进程身份、工作目录及 Run 后再放行。
3. 只中断 A 的完成回执。先看 B 能否照常产出候选，A 在 Center 是否仍未确认；保留 A 的配对和数据目录。恢复后用新浏览器从原任务打开 Run 与候选，核对原节点、代次、候选 SHA 及检查，确认没有新增执行或候选。回执未知时勿重派。

候选 `db0e668ee73375a29c9e4a1a98114b5751f3ebfe` 含 [Windows shim 修复](https://github.com/5intro/Coordica/pull/73)。该候选已在单台 Linux 宿主的隔离 TLS 网络中用编译版、Chromium 和合成执行器观察到两进程同时存活，也验证了租约内 A 的完成请求抵达 Center 前丢失、B 正常完成及重启读回。相同候选的 Windows x64 与 macOS arm64 真机并发和断线、陌生队友独立首单、经授权的真实模型工作区执行仍待验收。
