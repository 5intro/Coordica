import type { Node } from '../api.generated';

const descriptions: Record<string,string> = {
  windows_reprobe_required:'原预检已失效，等待本机重新核验',
  windows_sandbox_config:'本机隔离配置无效',
  windows_sandbox_probe_failed:'隔离运行探测失败',
  windows_sandbox_read_failed:'隔离环境无法读取工作区',
  windows_sandbox_write_failed:'隔离环境无法写入工作区',
  windows_sandbox_readonly_violation:'只读隔离校验失败',
  windows_command_denied:'隔离命令审批或权限被拒',
  windows_startup_encoding:'启动参数或编码校验失败',
  windows_network:'环境网络错误',
  windows_execution_unready:'隔离执行环境未就绪',
};

export function preflightStale(node: Node, disconnected: boolean) {
  const age = Date.now() - Date.parse(node.last_seen);
  return disconnected || node.revoked || !Number.isFinite(age) || Math.abs(age) > 30000;
}

export function RunnerPreflightStatus({node,stale}:{node:Node;stale:boolean}) {
  if (!/^windows(?:[\/-]|$)/i.test(node.platform)) return null;
  const r = node.execution_preflights ?? [];
  if(stale) return <p className="hold">上次隔离报告，当前未核实。恢复连接后重新核对。</p>;
  if(node.execution_preflight_version !== 1 || !r.length) return <section className="panel">
    <h3>实际隔离预检</h3><p className="hold">未取得本机 Codex 所需的实际读写或只读隔离预检证据。版本探测成功不代表可以执行。请核对中心与 Runner 版本及本机隔离环境。</p>
  </section>;
  return <section className="panel">
    <h3>实际隔离预检</h3>
    {r.map(item=><p key={item.tool+':'+item.role}>
      <strong>{item.tool} · {item.role === 'review' ? '只读审查' : item.role === 'leader' ? 'Leader 预检' : '工作区读写'}</strong> · {' '}
      {item.ready && item.code==='ready' ? '最近一次预检通过；执行前仍需核验' : descriptions[item.code] ?? '预检未通过'}
    </p>)}
    {r.some(item=>!item.ready) && <p className="hold">失败角色不应领取任务。由本机处理环境问题并重新预检，请 Owner 核对原任务，不要改派或降低隔离强度。</p>}
  </section>;
}
