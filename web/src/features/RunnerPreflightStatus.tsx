import type { Node } from '../api.generated';
import { FormalExecutionHistory, formalHistoryCodeLabel } from './FormalExecutionHistory';

const descriptions: Record<string,string> = {
  windows_reprobe_required:'原预检已失效，等待本机重新核验',
  windows_sandbox_config:'本机隔离配置无效',
 windows_sandbox_proxy_config:'沙箱独立代理配置不受支持；请核对本机配置',
  windows_sandbox_probe_failed:'隔离运行探测失败',
  windows_sandbox_read_failed:'隔离环境无法读取工作区',
  windows_sandbox_write_failed:'隔离环境无法写入工作区',
  windows_sandbox_readonly_violation:'只读隔离校验失败',
  windows_command_denied:'隔离命令审批或权限被拒',
  windows_startup_encoding:'启动参数或编码校验失败',
  windows_network:'环境网络错误',
  windows_execution_unready:'执行环境未就绪；基础通过时仍可能是正式执行受阻，请在原机诊断',
};

export function preflightStale(node: Node, disconnected: boolean) {
  const age = Date.now() - Date.parse(node.last_seen);
  return disconnected || node.revoked || !Number.isFinite(age) || Math.abs(age) > 30000;
}

export function RunnerPreflightStatus({node,stale}:{node:Node;stale:boolean}) {
  if (!/^windows(?:[\/-]|$)/i.test(node.platform)) return null;
  const r = node.execution_preflights ?? [];
  if(stale) return <><p className="hold">上次隔离报告，当前未核实。恢复连接后重新核对。</p><FormalExecutionHistory node={node} stale/></>;
  if(node.execution_preflight_version !== 1 || !r.length) return <><section className="panel">
    <h3>基础沙箱隔离预检</h3><p className="hold">未取得本机 Codex 所需的实际读写或只读隔离预检证据。版本探测成功不代表可以执行。请核对中心与 Runner 版本及本机隔离环境。</p>
  </section><FormalExecutionHistory node={node} stale={false}/></>;
  return <><section className="panel">
    <h3>基础沙箱隔离预检</h3>
    {r.map(item=><p key={item.tool+':'+item.role}>
      <strong>{item.tool} · {item.role === 'review' ? '只读审查' : item.role === 'leader' ? 'Leader 预检' : '工作区读写'}</strong> · {' '}
      {item.ready && item.code==='ready' ? '最近一次预检通过；正式 Agent 执行未由此证明' : descriptions[item.code] ?? '预检未通过'}
      {item.isolation_read&&<small> · 读取通过{item.isolation_write?' · 写入通过':''}{item.isolation_read_only?' · 只读隔离通过':''}</small>}
      {item.proxy_inheritance&&<small> · 代理变量存在性：{item.proxy_inheritance==='matches_presence'?'符合预期（不代表值和联网已核实）':'与配置不符'}</small>}
      {node.formal_execution?.find(f=>f.role===item.role)?.state==='blocked'&&<small className="hold"> · 正式执行受阻：{formalHistoryCodeLabel(node.formal_execution.find(f=>f.role===item.role)?.code)}</small>}
      {node.formal_execution?.find(f=>f.role===item.role)?.state==='verified'&&<small> · 上次正式诊断通过（非当前任务验收）</small>}
      {item.network_state&&<small> · 网络：{item.network_state==='reported_unavailable'?'报告网络告警（不等同文件隔离失效）':'未做实际连通性测试'}</small>}
    </p>)}
    {r.some(item=>!item.ready) && <p className="hold">失败角色不应领取任务。由本机处理环境问题并重新预检，请 Owner 核对原任务，不要改派或降低隔离强度。</p>}
  </section><FormalExecutionHistory node={node} stale={false}/></>;
}
