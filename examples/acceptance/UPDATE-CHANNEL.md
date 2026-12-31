# Coordica 签名更新试点：首次配置

这是维护者授权的 P1/P2 两轮更新验收渠道。旧试用包以及未启用新监督器的普通启动不会自动安装。**首次配置必须从已经包含更新入口的基线 2a74b21514047580b017beaeebfd056a0844846c 开始**，不是没有按钮的 0.2.5-dev 旧包。如果此基线尚未构建，使用隔离干净 checkout，先按 [构建说明](../../README.md#build-reference) 构建前端及主程序，再在同一个提交构建 `./cmd/coordica-updater`。

## 信任发布渠道
本试点发布公钥（Ed25519，标准 Base64）：

```
1ODV1G58zyEU+OeskSo6QfcxiOXm9doV/s6uLCsUuTA=
```

在可信的 5intro/Coordica 仓库和 Owner 交接中核对同一个公钥，再把它写入实际启动进程的 `COORDICA_UPDATE_PUBLIC_KEY`。不要从更新清单本身自动采信新公钥，也不要把私钥放进项目、客户端或聊天。Windows PowerShell 当前会话中：

```powershell
$env:COORDICA_UPDATE_PUBLIC_KEY = '1ODV1G58zyEU+OeskSo6QfcxiOXm9doV/s6uLCsUuTA='
```

macOS/Linux shell：

```sh
export COORDICA_UPDATE_PUBLIC_KEY='1ODV1G58zyEU+OeskSo6QfcxiOXm9doV/s6uLCsUuTA='
```

如使用 supervisor，公钥须与原有环境一起继承给子进程；永久启动脚本只设置公开公钥。

## 更新验收（中心与分节点）
按 [升级前检查和前台监督器说明](../../README.md#source-upgrade) 备份并安全停止原进程，确认项目暂停和未收尾执行为零。在独立安装目录运行由基线构建的 `coordica-updater`，指定实际原程序与独立原数据路径，沿用原启动参数；不另起旧程序或重新配对。普通 host 服务仍只能下载校验，不能声称已安装。若暂时未使用监督器，先使用独立试点数据，而不是覆盖已工作的安装。

等待 P1 正式发布并通知后，点「软件更新」→「检查更新」→「更新并重启」。记录原提交、目标提交，重启后重新打开网页核查实际提交、原项目与节点身份；目标提交未出现时先核查本机监督器结果，不盲目重新点击。P1 用户验收通过后，才发布 P2。原生 Windows/macOS 真机激活尚需验收，Linux 独立合成试点已经通过。

签名制品由维护者基于通过验证的干净主干提交构建，附源码版本、哈希和签名清单；仅在 GitHub release 完整并实际可读后通知。该试点不等同于生产稳定发布。
