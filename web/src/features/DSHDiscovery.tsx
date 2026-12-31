import type { Capability, Node } from '../api.generated';

export type DSHDiscoveryCapability = Capability & { executable_source?: string; discovery_code?: string };
export const dshWindows = (node: Node) => /^windows(?:[\/-]|$)/i.test(node.platform);

const sources: Record<string,string> = {
  explicit:'手动指定的本机 CLI', path:'启动环境 PATH', desktop:'已安装 DSH 桌面应用入口',
};
const codes: Record<string,string> = {
  ready:'CLI 版本与 ACP 探测通过',
  entry_not_found:'未找到 DSH CLI 入口',
  explicit_unavailable:'手动指定的 CLI 已失效，需在本机修复或明确清除；不会回退',
  path_unsupported:'CLI 路径或入口类型不支持，需在本机核对',
  version_failed:'CLI 已找到，但版本探测失败',
  acp_catalog_failed:'CLI 版本与 ACP 握手已通过，但 ACP 会话或模型目录探测失败',
  acp_handshake_failed:'CLI 已找到，但 ACP 握手失败',
  probe_stop_unknown:'原 CLI 探测进程未确认停止，请在本机核对；暂不可重探或变更',
  probe_guard_failed:'探测安全保护初始化失败，请在本机核对权限',
  startup_environment_stale:'已通过桌面应用找到入口，但 Runner 启动环境 PATH 可能较旧；请在本机核对',
};
export function dshSourceLabel(source?: string) {
  return source && sources[source] ? sources[source] : '未确认入口来源';
}
export function dshDiscoveryLabel(code?: string) {
  return code && codes[code] ? codes[code] : '尚无新版 CLI 发现证据';
}
export function DSHDiscovery({ node, capability, stale }: { node: Node; capability?: DSHDiscoveryCapability; stale: boolean }) {
  const policy = node.tools?.find(t=>t.tool==='dsh');
  const schedulingDisabled = node.revoked || node.disabled_new_work || node.draining ||
    (node.scheduling_configured && (!policy?.enabled || (!policy.implement && !policy.review)));
  return <section className="form-stack" aria-label="DSH CLI 发现">
    <h3>DSH CLI 发现</h3>
    {stale ? <p className="hold">当前节点未核实。上次发现：{dshDiscoveryLabel(capability?.discovery_code)}</p> : <p>最近发现状态：{dshDiscoveryLabel(capability?.discovery_code)}</p>}
    <p>入口来源：{dshSourceLabel(capability?.executable_source)}</p>
    {!stale && capability?.discovery_code === 'startup_environment_stale' && <p>{capability.available ? '桌面入口上次探测可用。' : '仍未确认此入口可用。'}</p>}
    {schedulingDisabled && <p className="hold">当前调度权限禁用或未授权；与 CLI 发现结果独立。</p>}
    <small>发现、版本与 ACP 证据不自动启用调度、不替换模型或节点归属。此处不显示本机路径、环境或凭据。</small>
  </section>;
}
