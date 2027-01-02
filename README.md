<p align="center">
  <img src="web/public/favicon.svg" width="64" height="64" alt="Coordica" />
</p>

<h1 align="center">Coordica</h1>

<p align="center"><strong>在一个工作台里，协调多台电脑上的 AI 编程 Agent。</strong></p>

<p align="center">整理需求 · 分配工作 · 跟踪执行 · 审查交付</p>

<p align="center">
  <a href="#getting-started">开始使用</a> ·
  <a href="#team-trial">固定版试用</a> ·
  <a href="#compatibility">运行环境</a> ·
  <a href="#handbook">使用指南</a> ·
  <a href="https://github.com/5intro/Coordica/releases">下载</a> ·
  <a href="https://github.com/5intro/Coordica/issues">反馈</a>
</p>

[![checks](https://github.com/5intro/Coordica/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/5intro/Coordica/actions/workflows/ci.yml)

队友通过执行电脑上的 Runner 提交需求。项目负责人（Owner）在 Center 确认目标和允许修改的范围，再批准任务。Runner 回传执行结果后，Owner 可以从原任务找到运行记录、候选提交和对应的检查结果。

| 我想做什么 | 从哪里开始 |
| --- | --- |
| 查看新版中心和分节点工作台 | 从 GitHub [构建当前源码](#build-reference)。已有安装请先读[升级前检查](#source-upgrade)。两种角色使用同一程序，工作台只提供本角色的入口。 |
| 先试用已发布的旧版 | 从 [开发预览包](#validation-reference) 解压程序，按[本机预览](#2-快速启动本地控制台)启动 Center。旧版不含新版工作台，查看首次启动界面无需模型账号。 |
| 作为队友接入已有中心 | 看[分节点入门](#runner-start)，在自己的电脑上配对 Runner、提交需求、查进度。无需另开 Center。 |
| 不在同一局域网，也没有可直连的 Center | 从同一版主干源码构建，按[通过服务器中继](#relay)接入。只有中继需要一个可达地址。 |
| 在已获授权的团队试用中交付首单 | Owner 和队友都从[固定源码](#team-trial)构建，先用一个项目和一台指定 Runner 人工核查首个候选。跨机验收见[两个 Runner 的试用入门](https://github.com/5intro/Coordica/blob/main/examples/acceptance/TEAM-TRIAL.md)。 |
| 了解当前开发进展 | 主干桌面的「总览」可进待办，「设置」可找配对与工具，「文档」可查项目已确认约定及来源。原生会话、节点调度和持续项目文档的实施阶段见[路线图](https://github.com/5intro/Coordica/blob/main/ROADMAP.md)。 |

个人非商业使用免费。团队、公司或商业使用需要另获书面授权。参见[许可与第三方声明](#许可与下载)。

Windows 团队交付：成员自行维护分支、提 PR，其他合格节点独立复核，由 Center 最终合并；新策略须显式选择，旧策略保留。[成员交付配置、实际权限及回退](examples/acceptance/NODE-DELIVERY.md)。

## 你可以用它做什么

- **集中管理开发工作**：从需求进入任务，到审查、集成和阻断处理，查看每项工作的状态与来源。
- **协调多台执行电脑**：通过 Runner 接入本机 Agent 工具，在中心查看节点活动、能力与正在执行的任务。
- **控制自动化范围**：为目标和任务设定允许修改的范围、预算与重试次数，关键决策由你确认。
- **检查每次代码交付**：对固定代码候选运行项目检查和独立 Agent 评审，保留结果与历史。
- **追踪审查问题**：保留结构化问题、处置依据和可信规则版本，支持配置当前提交的外部审查门禁。[审查协议](api/review-evidence.md)
- **继续被中断的工作**：核对执行状态、处理阻断，在原有授权和预算内恢复任务。

### 从需求到交付

1. **添加项目与需求**：选择仓库，设置项目检查，整理需要完成的工作。
2. **确认基线与目标**：审阅项目分析，确定架构、验收标准、允许范围和预算。
3. **接入 Runner**：为每台执行电脑配对，选择可用工具与角色。
4. **启动任务**：查看规划与执行进展；需要人工决定的事项进入阻断处理。
5. **审查与集成**：检查固定候选及独立评审结果，按项目配置集成代码。

自动化默认关闭。启用后仍受已批准的目标、范围和预算约束；新目标、重大变化、受保护改动与外部权限需要单独授权。

已确认停止的失败可交给当前选定的 Leader 只读分析：在原任务剩余次数内返工、对明确的审查输入故障重试同一候选，或在既有目标内安排一次职责不同的关联修复。关联修复沿用普通开发、测试、审查和集成门禁；同范围改名重建、递归派生、重置累计用量或降低验收均不允许。来源、策略或授权变化会拒绝旧计划；无法安全处理时保留阻断。暂停或关闭自动化不会启动诊断。Owner 可通过 `GET /api/v1/failure-assessments/{id}` 查询规划记录关联的固定失败来源及处理结果。

检查失败先保留固定候选和命令证据，再区分代码、测试、运行环境与检查配置。Leader 可在剩余平台重试次数内重跑同一候选的检查，不启动开发、不修改代码或重置次数。未声明的检查输出、无效检查配置或无法启动的检查命令交给 Owner 修正，不消耗代码修复次数。

## 如何组织你的电脑

| 角色 | 用途 |
| --- | --- |
| **中心（Center）** | 管理一个项目，保存任务与历史，协调检查、评审和代码集成 |
| **执行节点（Runner）** | 在每台电脑上调用本机 Agent 工具，领取工作并回传结果 |
| **Web 控制台** | 在中心电脑上管理项目、授权、节点与运行状态 |
| **统一 MCP** | 从聊天客户端查询项目、提交需求、完成接入或发起咨询 |

中心与 Runner 使用同一个可执行文件。可以先在一台电脑上配置两种角色，再接入其他电脑。Web 控制台嵌入程序，无需另部署 Web 服务、Redis 或消息队列。

<a id="getting-started"></a>

## 开始使用

### 1. 选择版本与安装位置

在 [Releases](https://github.com/5intro/Coordica/releases) 下载适合电脑的包，核对 `SHA256SUMS`，解压到固定目录，并阅读包内 `START-HERE.txt`。

下载包自带程序，不需要安装 Go 或 Node。准备好 Git、所需 Agent 官方 CLI 及其登录配置。已有安装请保留原数据目录、节点身份和配置；升级步骤见[运行维护](#operations-reference)。

想使用新版工作台，请按[从 GitHub 重建中心与分节点](#build-reference)构建。已有安装先看[升级前检查](#source-upgrade)。主干与发布包即使显示相同版本号，内容也可能不同。

团队试用以指定的完整提交 SHA、目标平台和二进制 SHA-256 为准。在 Actions 中打开该提交的构建，查找对应平台的 `Verify build provenance and CLI` 步骤。主干 `push` 构建的 `commit` 是实际主干提交，PR 构建可能使用 GitHub 的测试合并提交。对收到的解包二进制，Windows 用 `Get-FileHash .\coordica.exe -Algorithm SHA256`，macOS 用 `shasum -a 256 ./coordica`，结果应与该次构建记录的 `sha256` 一致。内部试用的交接说明应指向指定制品与固定源码；通用开发版本号不足以确定下载对象。[CI 构建记录](https://github.com/5intro/Coordica/actions/workflows/ci.yml)

<a id="team-trial"></a>

#### Codex 团队试用的固定源码

仓库中的[两个 Runner 的试用入门](https://github.com/5intro/Coordica/blob/main/examples/acceptance/TEAM-TRIAL.md)包含首装排查、断线回执复跑命令和实机验收标准。

本轮试用使用 `54206fc5eca08aa1d4c7f24768f3c855592c8b8d`。这个提交的 Linux、macOS 和 Windows 检查已通过，Actions 运行没有提供下载制品。旧 `v0.2.5-dev` Release 指向 `8313d7b550d484785479e29a1f6566ebe2a0f02a`，请用下方的固定源码构建本轮试用版。[固定源码](https://github.com/5intro/Coordica/tree/54206fc5eca08aa1d4c7f24768f3c855592c8b8d) · [三平台 CI](https://github.com/5intro/Coordica/actions/runs/47345953920)

本节随主干维护，检出固定提交后请保留本页对照。准备 Go `1.27.2`、Node `24`、npm、Git 和 Python 3。在新目录依次运行以下命令。编译前 `git diff --exit-code` 应通过。

```sh
git clone --no-checkout https://github.com/5intro/Coordica.git Coordica-trial
cd Coordica-trial
git checkout --detach 54206fc5eca08aa1d4c7f24768f3c855592c8b8d
npm --prefix web ci --include=dev
npm --prefix web run build
git diff --exit-code
go build -buildvcs=true -trimpath -o bin/ ./cmd/coordica
```

在 macOS arm64 运行 `python3 scripts/verify_ci_build.py --commit 54206fc5eca08aa1d4c7f24768f3c855592c8b8d --platform darwin-arm64`，在 Linux x64 将平台改为 `linux-amd64`。Windows x64 使用 `py -3 scripts/verify_ci_build.py --commit 54206fc5eca08aa1d4c7f24768f3c855592c8b8d --platform windows-amd64`。该检查读取刚构建的二进制，核对平台、源码提交和 CLI 入口，并输出该文件的 SHA-256。记录本次自建二进制的摘要；收到获准的交付归档时，分别与交接记录核对归档及其解包二进制的摘要。独立构建只需核对固定提交、平台和该次构建的记录，不要求与另一份制品逐字节相同。

进入构建后的 `bin` 目录，按下一节预览控制台。按 Ctrl+C 退出预览后，在**同一个终端**运行 `cd ..`，回到含有 `go.mod` 和 `examples/` 的 `Coordica-trial` 根目录。Linux 队友可从这里运行离线首单，脚本会用临时目录启动 Center、配对 Runner，并在重启后核对候选。它使用合成 Codex，无需模型账号。

```sh
python3 examples/acceptance/tools/local-center-runner.py --coordica ./bin/coordica --codex-pilot
```

**从工作台手工走首单时**，按[固定版本的样例说明](https://github.com/5intro/Coordica/blob/54206fc5eca08aa1d4c7f24768f3c855592c8b8d/examples/acceptance/README.md#默认关闭的-codex-内测主机选择)为隔离样例启动 Center，在它的 `serve` 命令中加 `--codex-pilot-routing`。只运行下一节的预览命令时，草稿页不会出现「Codex 内测执行主机」。

1. 尚未登记项目时，Owner 从「Agent 管理 → 配对节点」签发一次性码，已有项目也可从「设置 → 运行与恢复 → 配对节点」签发。队友按[固定版手工配对](https://github.com/5intro/Coordica/blob/main/examples/acceptance/TEAM-TRIAL.md#固定版手工配对)启动 Runner。项目就绪后，在 Runner 打印的本机工作台地址（默认 `http://127.0.0.1:8081`）点「提交需求」。提交后在「本机提交记录」展开对应需求的「技术详情」，即可取得需求 ID。Owner 在 Center 需求池核对同一需求 ID 和来源节点，将原需求关联到本次目标并完成目标授权。
2. 样例 `task.json` 的 `tool` 默认为 `dsh`。手工首单先在「设置 → 系统 → 工具与模型」将「默认开发工具」选为 `codex` 并保存，保持自动化关闭。在目标内建草稿时，核对目标、验收条件和允许路径，在「Codex 内测执行主机」选本次授权的 Runner。核对「实现工具」为 `codex`，并在「Agent 管理」核对该节点生效的模型和思考强度，再回到原草稿点「批准执行」。
3. 重启后用原 Center 数据目录登录。从「设置 → 运行与恢复」按任务找到开发 Run，在该行详情核对 Run ID 和节点；到「审查池」选择同一任务的候选，在「技术详情：固定版本证据」核对提交 SHA 和候选页的检查结果。

固定版已有隔离 Linux、配对 Runner 和本地替身的单次领取、检查与重启读回记录。首日人工验收以原任务、原 Run 和候选提交 SHA 为准。如果领取或完成回执缺失，保留原记录，待同一 Runner 回连后再核对。Windows 和 macOS 队友仍需在各自机器验证安装、私网配对和真实工具的工作区执行。

### 2. 快速启动本地控制台

只想先了解控制台，可以在解压目录打开终端，用一个尚不存在、与源码和正式数据分开的目录启动。无需先配置模型、创建项目或接入 Runner。

macOS / Linux：

```sh
./coordica serve --data "$HOME/coordica-first-look"
```

Windows PowerShell：

```powershell
.\coordica.exe serve --data "$HOME\coordica-first-look"
```

保持终端运行，在同一台电脑打开 [本机控制台](http://127.0.0.1:8080)，使用上述数据目录中的 `owner.token` 登录。该令牌只供你管理中心，不要发送给 Agent、写入仓库或放进反馈附件。

这一步以前台方式运行，不会安装后台服务、配置 Leader、配对 Runner 或开始开发。体验结束后按 Ctrl+C 停止，再按下面的步骤配置正式中心，避免端口冲突。若已有中心占用该端口，请先使用现有控制台，不要另启实例。

### 3. 配置中心

选择一台电脑作为中心，指定项目仓库、数据目录和原生 Codex 路径，再注册统一 MCP。详细命令见[可信中心、项目初始化与 MCP 安装](#setup-reference)。

初始化并启动中心后，在这台电脑打开 [本机控制台](http://127.0.0.1:8080)，使用中心数据目录中的 `owner.token` 登录。该令牌仅供你管理中心，不要发送给 Agent 或写入仓库。

### 4. 接入执行电脑，开始项目

<a id="runner-start"></a>

#### 分节点入门

**先核对两台电脑各自的程序。** 以下说明适用于[从这份源码构建](#build-reference)的分节点工作台。[旧发布包 v0.2.5-dev](https://github.com/5intro/Coordica/releases/tag/v0.2.5-dev) 来自 `8313d7b5`，不含这里的新版 Dock。同样显示 `0.2.5-dev` 的两台电脑也可能运行不同界面。先按[安装说明](#1-选择版本与安装位置)核对各自的平台和程序摘要。装有 Go 时，可用 `go version -m ./coordica`（Windows 用 `go version -m .\coordica.exe`）查看 `vcs.revision`。若没有该字段或 `vcs.modified=true`，仅凭提交号无法确认构建内容。

以下以跨机 HTTPS 直连和前台命令为例。若收到的是中继接入文件，请改走[中继配对](#relay)，成功后直接看第 3 步。参加固定版试用请按[固定版手工配对](https://github.com/5intro/Coordica/blob/main/examples/acceptance/TEAM-TRIAL.md#固定版手工配对)操作。已通过 [MCP 接入](#network-reference)并启动的电脑可直接看第 3 步。

**1. 向 Owner 领取配对资料。** Owner 在「Agent 管理 → 配对节点 ＋」填写节点名称，点「生成配对码」，通过可信渠道向你发送中心的完整 HTTPS 地址、公共证书 `center.crt` 和一次性配对码。每台电脑单独配对。私钥和 `owner.token` 留在中心。

**2. 首次配对。** 和 Owner 核对证书的 DER SHA-256 指纹，将证书保存在固定位置。把配对码单独存成仅自己可读的 UTF-8 无 BOM 临时文件。

在程序目录打开终端，替换所有尖括号占位符。文件和目录都用本机绝对路径，节点数据选独立空目录。Windows PowerShell 将 `./coordica` 换成 `.\coordica.exe`。若要指定已安装的 Codex，可在配对命令末尾加 `--tool-executable "codex=<可执行文件路径>"`。

```sh
./coordica pair --center "<中心 HTTPS 地址>" --ca "<center.crt 路径>" --code-file "<配对码文件>" --data "<节点数据目录>" --name "<约定节点名>" --capacity 1
```

看到 `Runner paired` 后记下节点 ID，删除临时码文件，保留证书和数据目录。

**3. 启动并打开本机工作台。** 前台运行时，每次只需下面这条命令，沿用配对时的目录。保持终端运行，在这台电脑打开 `Runner console ready` 打印的地址，默认是 `http://127.0.0.1:8081`。已在运行就直接打开页面。

```sh
./coordica runner --data "<节点数据目录>"
```

**4. 核对接入和任务。** 底部 Dock 有十个入口。悬停可看名称，也可以按左右方向键选择、按回车打开。请在 Runner 自己的页面使用以下路径，无需输入 Owner 令牌。

| 要做的事 | 在本机工作台操作 |
| --- | --- |
| 确认是原节点 | 打开「设置 → 节点 ID」，请 Owner 核对同一 ID 和持续更新的「最后上报」。在「Agent 管理」查看工具探测、调度权限与模型偏好。请 Owner 在中心调整配置。工具探测无法证明已登录。 |
| 提需求 | 点「新需求」或「向 Leader 提要求」，填写标题、原始需求和成功条件，点「提交到中心」。在「本次提交回执」复制需求 ID。可在「需求池」核对原文。提交不会自动批准或派发任务。 |
| 围绕某个任务提需求 | 在「任务池」选中任务，点「关联此任务提需求」。若原任务已改派且本机不再可见，需重选任务或明确取消关联。 |
| 看到已绑定任务 | 「总览」显示已批准、主责份额确认绑定本机、尚无首次领取记录的任务。点标题查看说明和验收条件。「任务池」可按标题、状态或 ID 筛选。暂停、前置依赖或配置不满足时联系 Owner，无需手动领取。 |
| 核对执行和交付 | 「总览 → 全部记录」或「任务池 → 执行记录」查看本机 Run。已领取时可能尚无活动上报。展开「技术详情」核对 Run ID、实际记录的参数和时间。在「阻断池」查看暂停、派发等待和未确认停止的执行。 |
| 查审查、测试、文档 | 「审查池」与「测试中心」按固定提交核对本机候选及检查计数。没有回执不能据此判为通过。「文档」仅展示本机需求的补充文档回执和 Owner 已明确共享的版本正文。 |

**断线与重连。** 本机服务和中心恢复后，已打开的页面会自动重试读取。离线时显示上次记录，隐藏共享正文并暂停提交。若提交后未收到回执，先查「本机提交记录」。需要重试时留在原页，保持标题、正文和关联任务不变，手动重试。刷新整个网页会丢失未提交表单。收到拒绝访问时页面清除原节点视图，请由 Owner 核对配对状态，勿直接另开新节点。

**与 P2 混用。** 建议先更新中心，再更新 Runner。旧 P2 工作台只能核对有本机执行记录的任务。新版 Runner 连接 P2 中心时仍可提普通需求，无法关联任务或查看新增的回执。双方都使用本版后再验收新功能。兼容模式不恢复派发，也不授予额外权限。

**页面打不开？** 未配对时没有网页向导。若提示找不到 `runner.json`，先核对 `--data` 是否指向原目录。若提示 `Runner console unavailable; execution continues`，执行进程仍可能在运行，勿重复启动。配对码过期、证书错误或中心离线见[接入排查](#network-reference)。

#### Owner 开始项目

在控制台配置项目检查、确认共享基线和目标，然后启动任务或按需启用自动化。首次使用可从[独立示例项目](examples/acceptance/README.md)开始。

检查可设置 `required_paths`（必需的仓库相对输入）和 `output_paths`（允许生成的未跟踪或忽略文件）。例如构建检查可声明 `required_paths: ["index.html", "src/main.ts"]`，并声明 `output_paths: ["dist/**", "node_modules/**", ".npm-cache/**"]`；具体目录由项目 Owner 确认，不根据工具名称自动放行。声明也可直接写进 `host-config --checks-file` 使用的每个检查对象。旧配置未声明输出时仍按零输出处理，不静默扩大权限。

必需输入用于检查任务的自身范围与前置依赖能否满足门禁，不能依赖尚未完成的后续或并行任务。输入契约不一致时，整批任务不落库；自动化开启且授权未变时，Leader 可使用原有有限规划重试次数纠正计划。运行检查前再次核对真实输入；检查后，已跟踪源码、索引和 HEAD 仍须匹配固定候选，即使生成目录在 `.gitignore` 中也必须显式声明。

<a id="compatibility"></a>

## 运行环境

| 项目 | 配置 |
| --- | --- |
| 下载包 | Apple Silicon macOS、Windows x64、Linux x64 |
| 运行依赖 | Git、所需 Agent 官方 CLI 及其认证配置 |
| 规划与开发 | 按实际能力选择已注册工具和模型；旧安装默认 Codex / `gpt-6.1-sol` |
| MCP 客户端配置 | Codex、Claude Code、Cursor、Kimi Code、pi；dsh 使用生成的 overlay |
| 连接方式 | 同机回环连接；跨机使用 HTTPS、公共 CA 与一次性配对码。主干另支持[出站中继](#relay)。 |
| 数据 | 中心使用 SQLite；运行数据与源码目录分开保存 |

普通开发任务使用 Runner 上安装的原生工具。Codex 使用 `exec --json`，dsh 使用 ACP，Claude Code 使用 `stream-json`。运行中的工具、模型和思考强度以该 Run 的配置证据为准。版本探针通过只说明 Runner 能识别该程序，工作区命令和候选交付仍需用实际任务验证。[工具注册表](https://github.com/5intro/Coordica/blob/main/internal/agent/registry.go)

Agent 管理页按工具实际报告的能力提供可选角色、模型与思考强度。安装 MCP 客户端与授予 Runner 执行角色是两项独立配置。

**运行信任边界。** Agent 和项目检查使用本机系统账号的权限。Git 范围检查限制代码集成，不能隔离本机文件或
撤销已经发生的读写；请只在可信私人开发环境启用自动化。运行不可信项目需要另行配置隔离环境，详见
[执行信任边界](SECURITY.md)。

macOS 请使用固定安装路径，按需要授权文件访问；开发版没有稳定的 Developer ID 分发签名，更新后系统可能重新请求权限。Windows 可以安装在 C 盘或其他可访问的本地磁盘（例如 `D:\Coordica`）。程序和数据目录可以分开，建议使用当前用户可写、支持持久 ACL 的 NTFS 目录与较短的绝对数据路径；不要对整个磁盘放宽权限，也不要为运行 Coordica 提升管理员权限。若安装盘不支持 ACL，程序仍可位于该盘，私有数据和凭据请放到支持 ACL 的目录（例如当前用户的 `%LOCALAPPDATA%` 下独立目录）。已有安装升级须保留原数据目录。中心管理控制台只在中心本机开放，远端 Runner 不取得管理权限。

## 独立审查协议与恢复

独立审查的输出协议由本次 Run 固定。当前结构化协议要求准确的规则摘要、问题与处置数组，旧式 `findings` 必须为空。
报告不符合协议时不采纳其中的同意/拒绝结论；只有已确认停止且固定工作区未变，才使用既有平台重试次数对同一候选重新独立审查。
重试不改变代码、范围、验收、已记录问题或累计用量；次数用尽、停止不明、工作区被改动或授权变化时保留阻断。

## Leader 活动

底部 Dock 的“Leader 活动”是独立对话追踪页，首页也有入口。页面展示公开消息、工具摘要、中心记录的执行状态，并集中回答初始化/规划问题；授权、范围与停止证明仍走对应决策流程。活动断线可手动续读，回答丢回执时保留原文和同一请求身份。暂停期间保存规划回答只排队，不恢复施工。历史执行没有问题关联时须重新评估后回答。

活动与业务审计分开：全局保留最近 4096 条、单条最多 2048 字节；不会回填升级前的活动。Owner 在 loopback 使用 `GET leader/activity` 和 `GET leader/activity/stream`；中心聊天通过 `read_leader_activity` 读取有界页面（`limit` 1–100，可带 `after` 或准确 `kind`/`id`/`generation`）。节点聊天和远程 Runner 监听没有 Leader 活动入口。工具回合结束不能作为完成、授权或停止证明。

## 连续协调与工作记录

需求与任务详情中的“工作记录”保存明确提交的讨论；它不会新建需求、发送施工消息、批准决定或恢复派发。
同一有限交互凭据换会话后，可用统一 MCP 的 `list_work_contexts` 找到已保存工作，
再用 `get_work_context` 读取当前事实、自己的记录与关联回复。多个匹配应由用户选择，不能猜测后执行。
`record_work_note` 只保存原话或既有对象引用，回执 `recorded_only` 不表示 Agent 已收到或采纳。
任意 harness 的私人历史不会自动同步；运行中施工通信仍需后续适配。

自由文本默认仅创建凭据及 Owner 可读。同名新凭据、同一节点的新凭据不会自动继承旧讨论。
节点只可读取共享安全事实、当前本机任务和自己的历史；任务改派后隐藏新执行详情，历史归属不授予新主机权限。
Owner Web 私有内容不自动转授中心 MCP。撤权先于幂等回放，恢复备份后旧凭据与旧游标失效。

| 操作 | 本机 Owner HTTP / `ctl --path` | 有限交互 MCP |
| --- | --- | --- |
| 列出已保存工作 | POST `work/contexts` | `list_work_contexts` |
| 当前事实与历史分页 | POST `work/context` | `get_work_context` |
| 明确保存讨论/固定引用 | POST `work/notes` | `record_work_note` |

有限交互 HTTP 路径为 `chat/work/...`；中心凭据仅在中心 loopback 使用，节点凭据可走受限远端监听。
上述入口调用同一应用用例，字段见公开 API Schema。读取需显式锚点、`limit` 1–100；
写入需当前 `expected_stamp`、`source.session_id/message_id` 与稳定的幂等键，引用需复制查询返回的完整版本与 stamp。
历史和引用独立分页；每次查询重新核对现有咨询、问题与当前版本，不能只按新注记序列判断是否出现新回复。
`stale`、`historical`、`truncated` 和不可用投影分别表示来源已变、历史版本、摘要省略和当前无权读取；摘要不能替代完整合同。
暂停期间可查询和保存记录；调用 Leader 的既有暂停规则保持有效。Web 未确认保存时保留当前凭据会话内的原请求，换页重试不换版本；浏览器重新载入不承诺保留未提交草稿。

例如 `coordica ctl --method POST --path work/context --body-file query.json --token-file <本机令牌文件>`；
`query.json` 为 `{"anchor":{"kind":"task","id":"<实际任务ID>"},"limit":20}`。
需要改变需求、范围或验收时，仍走已有修订、分析与 Owner 决策流程。

## 测试条目、需求验收与补测


**测试资源管理器（Center 优先）** 是测试中心默认入口。选择已记录的候选、历史验证或初始化固定提交，也可手动填写完整 SHA。左侧按文件展开源码测试宣告和可核验用例，中间显示单项状态、真实执行节点与原记录，右侧查看固定提交源码、行号和摘要；不从正在修改的工作区读取，不拉取远端、不运行发现脚本。敏感、受保护、非普通文件不展示，源码中可识别凭据和本机路径脱敏，超限文件/清单不冒充完整覆盖。Go 使用标准 AST 识别顶层测试，JS/TS/Python 先识别文件；只有精确文件路径的完整结构化报告才能显示单项结果。静态声明不是已执行，最近可核验报告也不等于当前计划验收。

- 单项 Go 运行：Owner 选择有效已注册检查。只支持可安全缩窄的 `go test -json` 及明确支持的参数（例如 `-count=1`、`-timeout=…`、直接包路径或 `./...`），由服务端重新核对固定源码、主机、套件版本与项目授权，生成独立有限诊断验证任务；禁用 Go 测试缓存，可能运行包初始化及 TestMain。即使命令退出 0，若没有所选用例的完整通过事件，仍不是成功诊断；平台未匹配或跳过时保留原回执。不能替代完整套件、需求验收或合并门禁。不支持的框架/命令请执行完整原套件。暂停时仅排队。
- 从源码新增关联条目，或在原条目保存相对测试源码路径，继续使用既有版本化验收约定、步骤与断言。源码和测试数据分别保留，不把浏览源码变成执行授权。
- Go JSON 输出与完整 JUnit XML 检查输出（`classname#name` 加报告中的精确相对测试文件路径）可用于对应条目；截断、重复报告标识、路径不明或仅命令级回执不算用例通过。测试运行器不输出结构化证据时照常工作，不伪造通过数。
- 新增接口仅在 Owner 本机控制台开放；不改变 Runner 领取、心跳、配对、固定候选、审查、节点权限或回执协议。旧 Runner 保留现有测试入口和命令级记录，不需为本阶段的 Center Explorer 功能重新配对。升级 Center 仍需按现有监督器暂停/停止门禁执行；这不是运行中热替换。Runner 自己的源码查看、更多框架原生收集和自动红/绿证据编排在后续阶段增量适配。


测试中心的“测试条目”记录验证目的、步骤、断言和黑盒、白盒、冒烟、回归、黄金旅程、端到端、长生命周期分类。条目定义与套件命令分开：条目不能增加可执行权限，只有 Owner 保存的套件提供检查命令。

先在“需求验收与补测”保存条款，再在条目中选择对应需求和条款。关联固定需求内容修订与验收计划版本；条款或条目修改后，旧执行不能自动变成新版本的通过证据。覆盖查询需要完整固定提交 SHA，套件、条目版本和被中心接受的静止验证 Run 必须一致。人工验收与代码已合并分别保留，不根据 Agent 的总结判为完成。

首个条目报告适配为 `go-json`，使用套件中的 `go test -json` 检查，条目标识为 `package#TestName`。输出必须包含实际测试运行及完整包终结事件；失败、跳过、截断、取消、旧 Run 和缺少条目报告均不算通过。完整 JUnit XML 输出提供第二种逐条报告适配；其他无结构化输出的检查仍仅显示命令级结果。验证目前在中心本机执行；多平台套件缺少平台证据时不会宣称条目通过。

覆盖查询自动列出缺失、待实现、未运行、失败、过期等缺口。“生成补测需求”将预览保存为关联的普通需求，交给既有 Leader 流程判断复用或新增工作；同一预览去重，来源修订后旧补测任务不能继续使用旧授权。它不恢复暂停、不启用自动化、不改测试命令。只有人工验收的缺口不会生成自动开发任务。补测材料超过 64 KiB 时整批拒绝，应拆分需求或精简条目。

| 操作 | 本机 Owner HTTP / CLI 路径 |
| --- | --- |
| 固定源码测试清单 | GET `tests/source-index?commit=...` |
| 固定测试源码 | GET `tests/source-file?commit=...&path=...` |
| Go 单项诊断执行 | POST `tests/source-case/run`，固定 commit/path/case_id 与已注册 suite/check/version |
| 条目分页与分类 | GET `tests/cases?limit=50&category=regression&after=...` |
| 保存条目版本 | POST `tests/cases`，`expected_version`、`case` |
| 读取当前验收计划 | GET `tests/acceptance/plan?requirement_id=...` |
| 保存验收条款 | POST `tests/acceptance`，`expected_requirement_version`、`expected_version`、`plan` |
| 固定提交覆盖与补测预览 | GET `tests/acceptance?requirement_id=...&commit=...` |
| 生成去重补测需求 | POST `tests/supplements`，`requirement_id`、`commit`、`expected_digest` |

这些操作复用中心用例、版本检查、幂等和审计；远端 Runner 与有限交互层没有验收政策写入权限。完整字段见公开 API Schema。更多框架及跨平台逐条证据聚合仍在后续计划中。

需求验收支持 Owner 对固定提交逐项确认人工条款、记录签收及撤销原因，并查看最近十次记录。
自动条款必须已有当前版本的完整测试证据；需求、验收计划或证据变化后，原签收显示为过期。
签收、自动测试和代码集成分别保留状态。撤回的需求仍可查询和撤销旧签收，不能重新签收。
本机 Owner CLI 可通过 `ctl --path tests/acceptance/signoff` 查询，使用同一路径 POST 提交版本化声明；有限 MCP 和远程节点不具备该权限。

## 可维护性审查

开发与独立审查遵守 [质量规范](QUALITY.md)，渐进拆分计划见 [AGENT.md](AGENT.md)。
`make quality` 和中心对固定主线/候选报告新增的文件规模、长行和 Go AST 风险提示；数字本身不自动拒绝合并，也不触发修复循环。
审查结合职责、依赖方向和改动范围作判断。其他语言复用项目已有的 lint、类型检查、构建与测试，不由中心自造语法解析器。
源码读取安全、固定候选与权限、独立审查及实际测试证据仍是必要条件。


<a id="validation-reference"></a>

## 版本与下载

- **发布包**：下载页提供版本说明、平台包和校验文件。使用该包内的 README 与 `START-HERE.txt`。
- **主干源码**：本文随主干更新，包含发布之后的改动。需求修订/撤回、模型与思考强度配置、GitHub PR 集成等主干功能，应使用包含对应改动的源码构建。
- **升级**：中心和 Runner 使用匹配版本。更新源码或合并代码不会替换正在运行的程序。

此前的预发布为 [v0.2.5-dev](https://github.com/5intro/Coordica/releases/tag/v0.2.5-dev)。主干与该发布的具体差异可查看[版本比较](https://github.com/5intro/Coordica/compare/v0.2.5-dev...main)。

<a id="handbook"></a>

## 使用指南

按需要展开配置与操作说明。

<a id="setup-reference"></a>

<details>
<summary><strong>可信中心、项目初始化与 MCP 安装</strong></summary>

### 保存中心配置

先选择固定安装路径、项目仓库与独立数据目录。下面的路径是占位示例，请替换为本机实际路径；带空格的路径需要加引号。

准备项目的真实检查命令，例如 Go 项目的 `checks.json`：

```json
[{"name":"Go tests","command":"go","args":["test","./..."],"timeout_seconds":300}]
```

下面以已有 HTTPS 仓库为例：先把你自己的仓库克隆到 `/projects/my-project`，确认本地和远端都有 `main` 分支及基础提交。将 `YOUR-ACCOUNT/my-project` 替换为实际目标，中心的读取与写入凭据须单独配置；仓库 URL 本身不授予权限。首次保存前，先确定连接方式和凭据，再执行下面的命令：

- **仅同机使用**：保留示例中的两个 `127.0.0.1:8080` 监听，不需要 TLS，其他电脑不能接入。
- **需要跨机 Runner**：在同一条 `host-config` 命令中，把 `--runner-listen 127.0.0.1:8080` 替换为 `--runner-listen 192.168.1.10:8443 --runner-url https://192.168.1.10:8443`，IP 换成中心实际固定地址；`--console-listen 127.0.0.1:8080` 保持不变。初始化会在该数据目录生成 `center.crt` 和 `center.key`，HTTPS 地址须在证书 SAN 中。只向 Runner 分发公共 `center.crt`，不分发私钥。
- **远端仓库凭据**：需要私有仓库读取或远端写入时，先按下方“中心服务的持久仓库凭据”准备文件，并把对应参数加入同一条 `host-config` 命令；不要只给临时 `serve` 进程配置。

以下是仅同机的新中心示例（跨机时先替换上述 Runner 参数）：

```sh
/installed/coordica host-config --host-role center \
  --path /chosen/config/center.json --binary /installed/coordica \
  --codex-executable /official/codex --data /chosen/runtime/center \
  --chat-profile /chosen/profiles/interaction.json \
  --repository /projects/my-project \
  --repository-url https://github.com/YOUR-ACCOUNT/my-project.git \
  --branch main --name my-project \
  --checks-file /chosen/config/checks.json \
  --console-listen 127.0.0.1:8080 --runner-listen 127.0.0.1:8080
/installed/coordica setup --host-role center \
  --host-config /chosen/config/center.json \
  --runner-data /chosen/runtime/developer-runner \
  --client generic --output /chosen/mcp --apply
```

`host-config` 不覆盖已有不同配置；完全相同的配置可幂等重试。上述示例不是既有中心的迁移命令；已初始化的配置与数据身份绑定，不要删除配置重跑、手改监听或改用另一个 data 目录冒充接续。需要改变既有部署时，先备份并核对对应版本的迁移方案。

Leader 在 Web 的「项目准备 → 分析选项 → Leader 工具与模型」选择。列表来自中心主机的实际能力探测，
模型和思考强度只使用工具报告的选项。可以随初始化请求一起保存，也可以先保存供统一 MCP 的 `open_project` 使用。
选择固定到每轮初始化、规划和咨询，修改配置不会替换旧执行的模型；工具不能确认所选参数时拒绝执行，不静默回退。
保存 Leader 和确认项目约定均不会恢复项目或开启自动派发。

中心不要求安装 Codex；未指定时保留 Codex 默认选择，需要在上述页面改为可用工具。

开发任务的默认工具和模型在「系统设置 → 系统自动化 → 工具与模型」选择，目录来自已配对 Runner 的实际报告。
Agent 管理中为某主机设置的模型与思考强度优先；每次运行固定领取时的参数，后续修改不会替换正在执行的模型。
任意注册工具仍需具备相应协议与角色能力，安装可执行文件本身不代表已经兼容。工具或模型不再可用时等待兼容
节点，不静默改用其他模型。非 Codex 工具承接目标内开发任务，需要升级 Runner 以支持结构化执行意图协议；
旧 Runner 不会领取这类任务。
`--codex-executable` 是可省略的旧式路径覆盖，也可使用 `--leader-tool-executable dsh=/absolute/path/to/dsh`。
新增兼容工具通过可信本机 `--leader-tools-file /absolute/path/to/tools.json` 注册，复用 Runner 的工具定义与协议驱动。
这些路径只由主机配置指定，Web 和 MCP 不接收可执行文件路径或启动参数。已有中心保持原配置，先在页面选择已发现工具即可。

`--client generic --output` 导出通用客户端配置。也可先运行 `coordica setup` 预览已发现的客户端，再按实际客户端选择配置并使用 `--apply`。配置冲突需要先处理，不应覆盖其他项目或已有身份。

通过已注册的统一 MCP 调用 `initialize_center {}`，或使用 CLI：

```sh
coordica host --host-config /chosen/config/center.json --action initialize
coordica host --host-config /chosen/config/center.json --action status
```

初始化创建项目草案并请求用户级服务启动。以状态返回和本机控制台确认服务已就绪。启动后审阅项目分析、配置非空真实检查，并由 Owner 确认基线；Goal 和任务另行批准。

### 中心服务的持久仓库凭据

终端中能 `git push` 或已登录 `gh`，不代表后台中心拥有凭据。选下面一种方式，在首次保存 `host-config` 时加入参数；这里只展示文件路径和格式，不要把真实秘密粘贴到命令行、聊天或仓库。

- **GitHub 仓库（含 GitHub PR 模式）**：加入 `--github-repository YOUR-ACCOUNT/my-project --github-token-file /private/coordica-secrets/github.token`。文件只含原始 GitHub API token，不加 `Bearer` 前缀；仓库必须匹配 `--repository-url`。未另设 Git Authorization 文件时，同一凭据也为这个固定仓库的 HTTPS Git 操作提供认证。权限要求见 [GitHub PR 集成](#github-reference)；保存凭据不自动启用 PR 模式。
- **其他 HTTPS Git 或显式独立 Git 凭据**：加入 `--git-auth-remote https://git.example.com/owner/project.git --git-auth-file /private/coordica-secrets/git.header`，并把 `--repository-url` 设置为完全相同的 URL。文件是一行服务商接受的 Authorization 值，例如 `Basic <base64(username:token)>` 或 `Bearer <token>`，不包含 `Authorization:` 字段名。Basic 编码不是加密，具体认证形式按服务商要求准备。Git 凭据本身不提供 GitHub PR API 权限。

文件使用固定绝对路径，放在源码外，与 Owner token、TLS 私钥、数据库、配置和交互 profile 使用不同路径。由你在本机安全创建：Unix 仅当前用户可读写（文件模式 `0600`）；Windows 使用当前用户的私密 ACL。托管服务从已保存路径读取凭据，不依赖交互终端的环境变量或临时参数。不要把凭据文件或其内容提交、打包、记录到日志。轮换同一路径的凭据后重启中心，并检查服务状态。

### 仓库与数据

`--repository` 指定本地源码输入，`--repository-url` 指定后续集成的 HTTPS 仓库或本机 bare Git 仓库绝对路径。省略 `--repository-url` 会把源码输入同时用作集成目标；普通非 bare clone 不能作为集成目标，因此上述示例显式指定远端地址。初始化不会自动 clone/fetch；新项目首次开发前需准备对应基础提交。

一个中心登记一个项目。新项目使用新的配置、data 和 profile；不要用新项目覆盖既有中心。macOS 建议将项目放在 `~/Projects` 等自行选择的目录，避免依赖聊天客户端的临时工作目录。

受限 MCP 不能确认基线或取得 Owner 权限，也不会隔离聊天客户端自身的其他终端、文件工具或本机权限。

</details>

<a id="relay"></a>

<details>
<summary><strong>不在同一局域网？通过服务器中继</strong></summary>

三端使用同一份[主干源码](#build-reference)。此入口适用于新建的前台实例，旧开发预览包和固定试用版没有这个选项。已有托管服务或已配对的直连节点请沿用原配置，勿对原目录重复初始化。

1. **服务器操作员**按[中继部署指南](https://github.com/5intro/Coordica/blob/main/examples/relay/README.md)构建独立程序 `coordica-relay`。初始化时只填中继的 IP 或域名，默认 TCP 9443。私人交付一份 Center 接入文件和每台 Runner 各自的接入文件。中继服务器不运行 Center 或模型。
2. **Owner** 按[两端接入步骤](https://github.com/5intro/Coordica/blob/main/examples/acceptance/RELAY-CLIENTS.md)启动 Center，在本机「设置 → Runner 配对与接入」为目标节点生成一次性邀请，通过可信私密渠道交付。
3. **队友**用自己的接入文件和这份邀请完成一次配对。日常在原目录启动 Runner，打开[本机工作台](#runner-start)，和 Owner 核对相同节点 ID 与新心跳。

两端主动出站，各自的管理页面保留在本机。接入文件包含私钥和核验对方所需的信任信息，不能公开、共用或提交到仓库。仅有 IP 不代表身份可信。断线时等原节点重连，核对原 Run 和回执后再决定下一步。

</details>

<a id="network-reference"></a>

<details>
<summary><strong>Runner 本机页面与局域网接入</strong></summary>

Runner 配对后，在对应电脑打开 `http://127.0.0.1:8081`，查看本机工具、任务与运行状态，或提交需求。需求提交不会自动启动开发；节点令牌保留在 Runner 中，不发送给浏览器。

在中心控制台的“中心配置与接入”中，为每台电脑生成一次性接入指令。跨机连接使用中心实际 HTTPS 地址与公共 CA，核对证书 DER 的 SHA-256 指纹；不要分享中心私钥或 Owner 令牌。

**已按前文跨机选项初始化的托管中心无需再运行 `tls` 或 `serve`。** 使用原配置 `/chosen/config/center.json`、原数据目录 `/chosen/runtime/center` 和已生成的 `/chosen/runtime/center/center.crt`，在控制台核对公布的 HTTPS 地址及证书指纹。不要另启 `.coordica-center` 或更换 data；那会是另一实例，不会延续原项目和节点。

仅同机配置没有跨机入口。还未初始化的新中心可返回[保存中心配置](#setup-reference)，先选择跨机参数再初始化；已有中心不能靠重跑 `host-config` 覆盖配置，部署迁移需另行核对。不要同时启动前台进程与托管服务争用端口。

将公共 `center.crt` 复制到 Runner 电脑，再通过其 MCP 客户端提供中心 HTTPS 地址、本机 CA 路径和一次性配对码。以中心节点页的心跳确认接入。配对码到期后重新生成；复制失败可重试同一条接入配置。

遇到证书错误，请和 Owner 核对中心网址的主机名或 IP、证书指纹和 `--ca` 指向的文件，保留证书校验。

若本机端口被占用，先核对正在运行的节点，避免误用另一节点的页面。确认本机没有在途任务后，停止本次前台 Runner，使用原数据目录在启动命令末尾加 `--console-listen 127.0.0.1:8082`（选用空闲端口），打开新打印的地址。

队友的本机页显示中心暂时不可达时，先检查连接，连通后在原页刷新。若本机页也打不开，先确认本机 Runner 是否仍在运行，再请 Owner 到「运行与节点」核对该节点。Owner 撤销配对后，Runner 收到中心拒绝会退出，本机页随之关闭。如需再次接入，由 Owner 签发新的一次性配对码，队友在本机重新配对并启动 Runner。

远端地址只提供节点接口，中心控制台仍在中心本机打开。使用 `0.0.0.0` 监听时，还需指定 `--runner-url https://实际地址:端口`；该地址必须被证书 SAN 覆盖。不要关闭证书验证。

</details>

<a id="workflow-reference"></a>

<details>
<summary><strong>目标授权、需求生命周期与工作台</strong></summary>

- **需求池**：保存输入和来源；主干支持内容修订、撤回及历史查看。变更涉及在途工作时，先停止并核对相关执行，再重新规划。
- **任务池**：查看允许范围、预算、执行与重试；任务不会因为一条聊天消息就获得新权限。
- **审查池**：查看固定候选、检查、独立评审与集成结果。主线或检查政策变化后，需要重新核对候选。
- **阻断池**：处理范围、预算、停止确认和其他需要 Owner 决定的事项。
- **Agent 管理**：查看节点能力，设置允许角色、容量和工具执行选项；模型与思考强度按可用目录选择。
- **测试中心**：配置快速合并检查、项目回归和发布验证套件，查看绑定代码版本的报告。示例见[测试配置](examples/testing/README.md)。

在确认共享基线后，保存目标、架构、验收要求、允许范围和有限预算，再批准精确版本。自动化只在这些边界内运行；受保护路径的改动与重大变化仍由 Owner 决定。

</details>

<a id="github-reference"></a>

<details>
<summary><strong>GitHub PR 集成与发布权限</strong></summary>

本节适用于包含 GitHub PR 集成的主干源码构建。项目默认使用 Git 模式；切换到 GitHub PR 前，先暂停项目，确认执行停止且没有待处理候选或未知发布操作。

在“代码集成”中配置目标仓库与必需检查。中心为任务维护 PR，完成固定候选检查、独立评审及 GitHub 必需检查后再请求合并。额外的 GitHub 审批要求仍须满足。

中心使用独立私密凭据文件，不借用 Runner 的账号。托管中心应在首次 `host-config` 中保存 `--github-repository` 和 `--github-token-file`，见[持久配置](#setup-reference)。下面仅展示独立前台进程的参数，不会修改托管服务；不要用另一个 data 目录接续既有中心，也不要与托管服务同时运行：

```sh
coordica serve --data /private/coordica-center \
  --github-repository owner/repository \
  --github-token-file /private/coordica-secrets/github.token
```

凭据文件只保存原始 API token，与源码、Owner token 和交互配置分开存放。Unix 禁止组和其他用户访问；Windows 使用当前用户的私密 ACL。轮换凭据后重启中心，不要把 token 放进 URL、命令参数或日志。

仓库配置需满足：

- 专用凭据具有该仓库 Contents、Pull requests、Commit statuses 写权限，以及 Checks 和分支保护读取权限。
- 分支保护要求指定检查通过、分支保持最新，并约束管理员；包含中心上报的 `coordica/review` 状态。
- 使用 merge commit 保留固定候选，不使用 squash、rebase 或 merge queue。
- 绑定 GitHub App 的检查使用可核验 App 身份的 Check Run；同名多个检查来源均需通过。

Coordica 不会修改仓库规则或跳过额外审批。暂停项目时只核对已有 PR 的事实，不创建或合并 PR。下载 Coordica 不授予本仓库的写权限；你的项目需要自己的仓库权限与凭据。

</details>

<a id="operations-reference"></a>

<details>
<summary><strong>暂停、恢复、备份与维护</strong></summary>

**暂停与恢复。** 暂停停止新派发，并请求在途执行结束。失联不等于已停止；在恢复前核对旧进程及远端 Git 状态。确认停止后，任务可在原有授权和重试次数内恢复；授权失效、重试耗尽或人工阻断需要 Owner 处理。

### 开发进度检查

系统设置中的 `progress_check_seconds` 默认 1800 秒（30 分钟，可配置为 1–86400 秒）。
到期后 Runner 通过下一次已有心跳提交当前 Run 的结构化活动计数，中心原子保存最近检查与审计；不创建额外对话或打断开发。
“已观察到活动”不是完成证明；“进展待确认”也不是失败证明。没有回复或没有活动不会消耗重试、取消或改派。
明确的执行失败仍走既有恢复流程，节点失联保留短租约与停止确认门禁，旧进程未知时不派发替代执行。
无截止时间的开发仅分配给明确报告 `progress_version=1` 的 Runner；旧 Runner 需要手动升级。
暂停、撤销、需求/目标版本以及固定候选核验保持生效。能力探测和心跳不证明模型有实际进展。

### 旧版 budget 阻断的安全恢复

项目 `total_budget_seconds` 和 ChatOverview `budget_seconds` 已是忽略的弃用字段，项目支出仅用于统计；默认不再执行任务、目标或规划的累计额度门禁，开发 Run 没有固定截止时间；用时持续累计统计。系统设置的 `enforce_time_limits` 显式开启后，才按正数可选额度和开发限时约束后续执行。审查、规划、初始化和具体程序操作仍有有限超时，重试与修复次数始终有上限。旧 `budget` 阻断不会自动清除，不能仅因项目总额度不再生效就恢复：

1. 先暂停项目并备份。在中心本机以 Owner 身份检查该任务的全部旧 Run；失联或终端消失不等于停止。需要时通过原 Run 的“确认已停止”操作提交实际进程树检查证据，等待执行结束和支出结算，确认没有未知旧执行，任务预留支出为零。
2. 核对重试次数、显式启用的可选额度，以及当前目标、基线、任务授权、政策和执行代次。预算耗尽、授权过期或代次不符时先处理相应授权，不能改数据库、清零支出或创建替代任务绕过限制。
3. 在准备允许派发时恢复项目，再刷新该任务，使用当前任务版本执行“恢复”。Owner CLI/API 的等价操作是 `POST /api/v1/tasks/<task-id>/resume`，请求体为 `{"expected_version": <刷新后任务的 version>}`；CLI 使用 `coordica ctl --method POST --path tasks/<task-id>/resume --body-file /chosen/resume.json --key <本次操作的唯一键> --token-file /chosen/runtime/center/owner.token`；`--path` 是相对路径，不加 `/api/v1/` 前缀，JSON 文件填写上面的当前版本请求体。从原中心的 Owner token 文件认证，不在参数里放 token 内容。重试同一请求使用相同幂等键；版本冲突时先重新读取状态，不盲目重复旧版本。
4. 重新查看任务、Run 与阻断状态，确认恢复结果。恢复保留累计支出，必要时消耗一次重试；已有发布意图仍按原候选核对，不因预算恢复而重新发布或改变授权。失败时保留阻断并根据错误处理，不通过修改弃用项目额度强行放行。


#### 仅调整任务修复次数（P2-15）

**新建任务与 Owner 后续扩额是不同授权。** 新建草稿（含 Leader 提案）初始自动修复轮数与瞬态重试次数各为 0–2，避免未经单独确认的初始任务获得更大的执行授权。超过该范围请先保存合法草稿，再打开任务详情 → 调整预算，核对版本、已用次数及执行停止结算，填写理由并由 Owner 明确批准。Owner 的单独调整各最多 100 次且不得低于已使用的次数；初始上限以上的草稿需 Owner 亲自批准任务，不属于 Leader 自动批准的初始额度。Codex 内测单次执行任务始终是修复 0、重试 0，不可扩额。这里的 6 次只是合法扩额示例，不是新的默认值或项目配额。任务创建 API/CLI 错误会给出实际字段及初始范围；任务预算调整请求给出实际字段、已用下限和 Owner 范围；MCP 的 `list_project_items/get_project_item`（中心交互，tasks）提供可读的 `task_budget`，含上限、已用、剩余、初始与 Owner 扩额范围及内测限制，读取不授予修改权限。

已设或未设累计时限的旧项目都可独立批准有限修复次数。任务详情的“调整预算”仅发送实际修改字段；累计时限为 `0` 表示未设累计上限，即使已记录正数用时，也不需要为了调整修复次数而设置时限。原累计用时、修复/重试计数、计时开关、候选和主机约束保持不变。批准前核对差异及理由，且要求执行已停止、结算完成和当前任务版本。

本机 Owner CLI/API 的等价操作是 `POST /api/v1/tasks/<task-id>/budget`。若当前版本为 7，已用修复次数为 1，需要把修复上限增加到 2，则保存以下 JSON 至本机 `repair-budget.json`（请使用真实当前版本和所需的有限上限，不要直接复用示例值）：

```json
{"expected_version":7,"max_repairs":2,"reason":"批准再修复一次，保留原累计时限和重试上限"}
```

用 `coordica ctl --method POST --path tasks/<task-id>/budget --body-file repair-budget.json --key <本次操作的唯一键> --token-file <原中心目录>/owner.token` 提交。只填写需要修改的 `budget_seconds`、`max_repairs` 或 `max_retries`；省略表示保留既有值，`null` 不接受。显式提交新的正数累计时限不得低于已使用额度；已有正数时限若要解除，须单独明确确认并提交 `budget_seconds: 0` 与 `clear_time_limit: true`。旧完整预算请求（含合法正数时限）仍可使用，旧零时限也可明确保留。操作审计记录调整前后上限及未改用量。重复相同幂等请求不会追加额度；版本变化请先刷新。

预算批准不会自动解除暂停、派发、启动 Run、消耗修复次数或跳过检查。核对原候选/证据、停止结算及授权后再使用当前版本的“恢复”操作。累计时限已耗尽且计时开启时，即便增加修复次数，仍需处理时间门禁。Windows 验收应使用隔离项目：分别在计时开、关时创建无累计时限且已有用量的暂停任务；只修改修复次数并核对任务版本、计数、原候选、执行代次和审计；重复请求、尝试过期版本、活动执行以及未经确认清除正数上限均应拒绝或幂等回放。升级不修改旧预算记录；若按发布指南安全回退到旧版本，已保存的数值和使用计数不变，但旧版预算编辑界面仍可能不支持零时限或部分请求，应保持原值，不为兼容旧客户端而改变真实额度。

**备份。** 从 Web 或 CLI 创建一致备份，保存到安全位置。备份包含数据库快照、引用材料及必要 Git 对象，不包含凭据；尚未上传的节点私人修改需要另行保存。

恢复到一个不存在的新目录：

```sh
./bin/coordica restore --from 备份目录 --data 新中心目录
./bin/coordica serve --data 新中心目录
```

恢复后的项目保持暂停，旧节点撤销。重新配对、核对 Git 外部状态后再恢复工作。

<a id="source-upgrade"></a>

### 网页签名更新与维护

中心 Owner 和本机 Runner 的页头提供「软件更新」。正式发布签名 Windows 制品后，已安装的兼容客户端无需本地编译；从原版本直接核对目标签名发布，按 [Windows 更新操作与旧版维护](examples/acceptance/UPDATE-CHANNEL.md) 安全升级。若 P3.2/P3.4 的原监督 Center 因待处理静止候选被旧门禁阻断，综合新版提供 [受限签名维护入口](examples/acceptance/UPDATE-CHANNEL.md#legacy-windows-maintenance)：正式签名发布及验收后，在仍运行的原现场预览、明确确认、等待原进程正常退出，再备份与激活；不绕过停止、远端回执或签名检查。成功后同一个独立签名副本也可用于 [日常监督启动](examples/acceptance/UPDATE-CHANNEL.md#daily-signed-supervisor)，无需本地编译。P2 起应用与独立监督器都内置正式 Ed25519 发布公钥，默认无需手动配置；显式无效的公钥配置或未签发的发布清单仍停止更新。P1 及更早的监督器不会随应用更新，须继续保留原 `COORDICA_UPDATE_PUBLIC_KEY` 环境配置，直至按指南维护监督器。检查只访问固定 GitHub 仓库的 `coordica-update-v1.json` 签名清单；比较实际构建提交时间和身份，而不是相同的 `0.2.5-dev` 标签。发现较新、同协议且与本机平台匹配的签名制品后，可以明确点击「下载并校验」。状态为「已核验并暂存」仅指制品字节，**不表示已安装或重启**。前台专用中心及分节点安装可选择下述独立升级监督器；普通启动、现有宿主服务目前只支持检查和暂存，不通过手工替换绕过安全停机门禁。


**前台中心及分节点签名更新与监督重启**

- 在独立、当前账号有权限的安装目录分别从同一干净提交构建 ./cmd/coordica 和 ./cmd/coordica-updater（Windows 后缀 .exe）。数据目录须独立于安装目录，不得由另一个中心或服务共享；不使用符号链接、未知挂载或其他旧二进制并行打开这一数据。不要以管理员身份绕过目录权限。
- 用独立监督器启动 `coordica-updater --target <绝对程序路径> --data <绝对中心数据目录> -- <原 serve 的其余参数>`。中心默认角色为 serve；分节点使用 --role runner，沿用原 runner 的本机控制台参数。监督器自己添加角色与 --data，不接受重复数据参数。需保留相同的可信环境、公钥和固定监听配置；不支持由 host/center-serve 管理的已有服务或共享安装。首次升级前应保留常规备份。启动时产生安装锁；监督器运行期间不要另起同一程序。
- 项目未暂停时先暂停，已经暂停不重复暂停；确认 Run/Leader/初始化/发布均无未结束执行、未知停止或未知远端结果。新版对静止候选逐项核对原材料与证据，只有受监督的目标兼容、备份及保全能力得到验证时才允许保留升级；尚未结束的候选、未经确认的交付与 DSH 跟进资源仍阻断。下载前、激活前分别显示预检；Owner 只读「重新核对停机准备」不会改变项目。点击「更新并重启」，只有通过原有本机认证、签名与精确制品校验，且实际入口已冻结后才安全关闭中心；已经暂存而激活检查不通过，解决具体阻断后明确选择「安装并重启」，不重复下载、不清除候选。
- Runner 的本机工作台必须可用，且没有 DSH 工作台试点或不明存活回执。更新请求在既有轮询的原始 claim 边界被处理，只在 active map、所有 spool 和 claim.json 全部清理后关闭此 Runner。若旧领取响应不确定，必须向中心提交原幂等键和请求，中心事务确认并封存“未产生分配”的原领取后才能移除本机回执；存在真实 Run 或老中心不支持此接口时保留原回执并推迟更新，不会为了升级终止已运行的任务。停机后持久保存原配对身份和配置，启动同一角色。
- 监督器等待原子进程真实退出并核实原角色数据锁已释放，保存独立私有数据快照（限制 2 GiB/25,000 项）及旧程序，然后同盘替换、原参数启动。新进程首先核对签名提交、实际健康端点和两阶段启动许可，再开放工作入口。页面重新读取到目标提交才显示「已启动目标版本」。不自动重新派发。
- 首次探测失败且能证明新进程退出时，恢复原始数据和程序再启动旧版本，保存失败新版数据；无法证明安全停机/回退成功时保留所有证据并停止自动替换。.update.pending 标记表示过程可能未完成，禁止盲目重启。该试点依赖可信单账号本机和专用安装/数据目录，不是任意服务的通用自升级，不保证防止另一旧程序或其他用户并行写入。实际 Windows/macOS 验收与正式发布状态均以对应 release 及发布回执为准，不以候选源码或合成测试代替。


**真实使用回归验收：** [2026-12-31 P1 验收](examples/acceptance/P1-2026-12-31.md) · [P1/P2 签名更新试点首次配置](examples/acceptance/UPDATE-CHANNEL.md) · [Windows 团队更新验收与回退](examples/acceptance/WINDOWS-TEAM-UPDATE.md) · [独立网络配置与固定候选交接](examples/acceptance/NETWORK-AND-HANDOFF.md) · [人工决策与真实测试执行记录](examples/acceptance/DECISIONS-AND-TEST-HISTORY.md) · [固定候选审查证据与版本兼容](examples/acceptance/REVIEW-EVIDENCE-AND-COMPATIBILITY.md) · [原机返修、持续规划与预算调整验收](examples/acceptance/CONTINUOUS-PLANNING-AND-REPAIR.md) · [候选公平调度及交付迁移](examples/acceptance/PUBLICATION-QUEUE-AND-MIGRATION.md) · [维护更新与受阻交付](examples/acceptance/DELIVERY-OUTCOME-AND-MAINTENANCE.md) · [Windows 综合维护验收](examples/acceptance/WINDOWS-COMBINED-VALIDATION.md)。

**维护者签名发布（首次需单独启用）**

构建与发布仍然是两步。维护者可从同一干净提交分别构建三个受支持平台的 Coordica 原始二进制，放入独立只含制品的目录，名称分别为 coordica-update-linux-amd64、coordica-update-darwin-arm64、coordica-update-windows-amd64.exe。使用独立的 ./cmd/coordica-release-manifest 命令：keygen --out <仓库外私有种子文件> 只在本机生成并保留 Ed25519 私钥，控制台只显示公钥；sign --artifacts <制品目录> --seed-file <私有种子文件> --tag <准确发布标签> --commit <完整源码提交SHA> 复核三个制品的干净构建身份及哈希，生成 coordica-update-v1.json，不会上传或覆盖旧签名。种子永远不放入 Git、聊天、发行制品或日志。公钥通过可信渠道配置到参与更新的机器。正式发布仍由维护者明确执行，GitHub Release 的标签及发布附件必须与签名清单一致，同时保留许可与第三方声明。未建立真实签名发布前，本功能不会假装发现可安装的新版本。

**升级前检查**

1. Owner 暂停项目，确认在途任务、进程及待送回执已收尾。失联或缺停止回执时保留现场，先核对原 Run。用原版本创建一致备份，另行保护尚未交付的节点修改、原配置和凭据。
2. 已安装的兼容客户端优先通过正式签名更新流程，不需要重新构建。仅在开发源码时使用独立目录[构建](#build-reference)并核对同一提交的中心和各台 Runner。确认新旧版本的数据和配置可兼容再切换；未确认兼容时不得将未经验证的新版指向原数据库。
3. 沿用原来的启动方式安全退出旧进程，保留旧程序和数据。先更新中心，再更新执行电脑。既有服务需核对其实际加载的程序路径，勿与前台进程并行启动或对原目录重新初始化、重新配对。
4. 核对工作台、原项目、节点 ID、持续更新的最后上报及原运行记录。按提示处理失效的授权，Owner 确认后再恢复派发。若核对失败，保持暂停，不让旧程序直接读取已被新版本改写的数据。

**权限。** 只授予实际需要的文件访问权限，不为减少弹窗授予全磁盘访问。Owner token、节点凭据、私钥与模型认证不应进入仓库、反馈附件或 Agent 提示词。

</details>

<a id="build-reference"></a>

<details>
<summary><strong>从 GitHub 重建中心与分节点、测试与打包</strong></summary>

准备 Git、Go 1.26 或更新版本、Node.js 24 和 npm。每台电脑在独立目录构建自己的平台版本。Web 页面嵌在程序中，先构建前端，再编译 Go。只刷新浏览器或只拉取源码不会更新运行中的页面。

**取得同一份源码**　从一个尚无 `Coordica-build` 子目录的位置开始，以下 Git 命令两端通用。任一步失败就停止。

```sh
git clone --branch main https://github.com/5intro/Coordica.git Coordica-build
cd Coordica-build
git rev-parse HEAD
```

Owner 记录完整提交 SHA。若另一台电脑输出的提交不同，在新克隆中执行 `git checkout --detach <Owner给出的完整SHA>`，再次核对 `git rev-parse HEAD`。参加[固定版内测](#team-trial)请使用该节指定的提交与步骤。

**Windows x64 · PowerShell**

```powershell
npm.cmd --prefix web ci --include=dev
if ($LASTEXITCODE -ne 0) { throw "npm ci failed" }
npm.cmd --prefix web run build
if ($LASTEXITCODE -ne 0) { throw "web build failed" }
go build -buildvcs=true -trimpath -o bin/coordica.exe ./cmd/coordica
if ($LASTEXITCODE -ne 0) { throw "go build failed" }
go version -m .\bin\coordica.exe
Get-FileHash .\bin\coordica.exe -Algorithm SHA256
.\bin\coordica.exe version
```

**macOS Apple 芯片**

```sh
(
  set -e
  npm --prefix web ci --include=dev
  npm --prefix web run build
  go build -buildvcs=true -trimpath -o bin/coordica ./cmd/coordica
  go version -m ./bin/coordica
  shasum -a 256 ./bin/coordica
  ./bin/coordica version
)
```

Linux 可用同一流程，摘要命令换为 `sha256sum ./bin/coordica`。在 `go version -m` 的输出核对 `vcs.revision` 与选定的 SHA 一致、`vcs.modified=false` 以及 `GOOS` 和 `GOARCH`（Windows x64 为 `windows/amd64`，Apple 芯片为 `darwin/arm64`）。分别记录各机摘要，不要求不同平台二进制相同。

**启动**　在仓库根目录先 `cd bin`。第一次预览中心看[本机预览](#2-快速启动本地控制台)，加入已有中心看[分节点入门](#runner-start)。已配对的前台 Runner 直接从第 3 步启动并沿用原节点目录。已有安装先按[升级前检查](#source-upgrade)核对。运行编译好的程序无需 Node.js。

维护者可运行 `make test` 与 `make check`；测试还需要 Python 3.10+。协议生成使用 `make generate`。打包脚本 `scripts/package-release.py` 使用已有平台二进制生成分发包与校验文件，不负责构建或上传发布。

</details>

<a id="interface-reference"></a>

<details>
<summary><strong>API、CLI 与 MCP 参考</strong></summary>

- 中心生命周期使用 `coordica host`，管理 API 可通过 `coordica ctl` 调用；完整子命令见 [CLI 入口](cmd/coordica/main.go)。
- 公共协议结构见 [API schema](api/v1.schema.json)。
- 工具注册示例见 [custom-acp.json](examples/tools/custom-acp.json)。
- 测试套件与调用示例见 [测试配置](examples/testing/README.md)。

### 执行意图与权限边界

原生执行意图协议（native execution intent v1）使用严格 JSON，包含 `version=1`、`status`、`requested_paths` 字符串数组、`reason` 和 `summary`。`completed` 不是完成证据；仍需核对实际代码变化、范围、固定基线和进程树停止，再进行独立评审与检查。意图与请求回执均不授予权限。

需要新增修改范围时，Agent 必须在任何编辑前停止，保持固定工作区无变化，以 `scope_requested` 提交新增路径及原因。确认停止与工作区状态后，中心在当前目标、政策和预算内评估；同一任务保留累计支出，规划重试有上限，不通过重新请求清零预算。

重大工作返回 `blocked` 并保持工作区无变化；重大工作不会自动批准，由 Owner 决定。`scope_requested` 与 `blocked` 均为停止交接，不能用模型文字或测试结果代替授权。

Web、CLI 与 MCP 遵守相同授权规则。普通聊天使用受限 profile；Owner 管理与确认操作在本机控制台或已授权的 CLI/API 完成。

</details>

## 许可与下载

**源码可见，个人非商业使用免费。** 允许个人非商业修改并在自己的设备上使用；个人商业用途、团队或公司使用及二次开发、向他人发布修改版均须事先另获书面授权。这不是 MIT 或 OSI 开源许可。正式条款见 [LICENSE](LICENSE)，授权申请可向本仓库维护者提交 Issue。

第三方组件保留各自许可，见 [第三方声明](THIRD_PARTY_NOTICES.md)。本许可不会仅因使用 Coordica 就要求你公开独立开发的项目。

## 反馈

通过 [Issues](https://github.com/5intro/Coordica/issues) 提交问题或建议。请附版本、操作系统、复现步骤与脱敏日志，不要提交令牌、私钥、个人配置或项目私密内容。
