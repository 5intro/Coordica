import type { Capability, Node } from '../api.generated';
import { ApiClient } from '../api/client';
import { NodeBuildIdentity } from "./NodeBuildIdentity";
import { FormalExecutionDiagnostic } from './FormalExecutionDiagnostic';
import type { LocalClient } from '../api/localClient';
import { DSHDiscovery, dshWindows } from './DSHDiscovery';
import { LocalDSHConfig } from './LocalDSHConfig';
import { RunnerPreflightStatus, preflightStale } from './RunnerPreflightStatus';
import { Icon } from '../components/material/icons';
import { platformLabel, time } from '../components/ui';

const diagnosticClient=new ApiClient('');

type Props = { node: Node; stale: boolean; openTools?: () => void; localClient?: LocalClient; refresh?: () => void };

function ToolSettings({ node, tool, capability }: { node: Node; tool: string; capability?: Capability }) {
  const saved = node.tools?.find(item => item.tool === tool);
  const roles = [saved?.implement && '开发', saved?.review && '独立审查'].filter(Boolean).join('、');
  const policy = !node.scheduling_configured ? '沿用中心默认权限'
    : !saved?.enabled ? '未启用调度' : roles || '未授权开发或审查';
  const model = capability?.model_discovery === 'reported' ? capability.models?.find(m => m.id === saved?.model) : undefined;
  const unverified = (saved?.model && !model) || (saved?.reasoning_effort && !model?.reasoning_efforts?.includes(saved.reasoning_effort));
  return <div className="runner-policy">
    <span>调度权限 · {policy}</span>
    <span>模型 · {saved?.model || '未指定'}</span>
    <span>思考强度 · {saved?.reasoning_effort || '未指定'}</span>
    {unverified && <small className="hold">探测报告未确认所选参数，请 Owner 核对配置。</small>}
  </div>;
}

export function RunnerTools({ node, stale, openTools, localClient, refresh }: Props) {
  const tools = node.capabilities ?? [];
  const passed = tools.filter(item => item.available).length;
  const reportStale = preflightStale(node, stale);
  const label = stale ? '上次工具探测' : '工具能力与诊断';
  return <section className="overview-hosts runner-tools">
    <header>
      <h2><Icon name="agents" size={18} />{label} <span>{tools.length ? `${passed} / ${tools.length} 通过` : '未上报'}</span></h2>
      {openTools && <button className="text-button" onClick={openTools}>详情 →</button>}
    </header>
    {!openTools && <NodeBuildIdentity node={node} stale={reportStale}/>}
    {!openTools && <RunnerPreflightStatus node={node} stale={preflightStale(node, stale)} />}
    {!openTools && <p className="muted">调度和模型配置由 Owner 管理；本机 CLI 路径可在支持的本机 Runner 单独配置。实际执行参数以每次记录为准。</p>}
    {(node.draining || node.disabled_new_work) && <p className="hold">本机已暂停领取新任务，原执行仍需核对停止回执。</p>}
    {tools.length === 0 && <p className="overview-empty">尚未报告 Agent 工具能力。</p>}
    {(openTools ? tools.slice(0, 4) : tools).map(capability => <div className="runner-tool" key={capability.tool}>
      <div className="overview-host-title">
        <strong>{capability.tool}</strong>
        <small>{capability.protocol}</small>
        <span className={capability.available && !(capability.tool === 'dsh' && reportStale) ? 'available' : 'muted'}>{capability.tool === 'dsh' && reportStale ? '上次报告 · 待核对' : capability.available ? '探测可用' : '探测不可用'}</span>
      </div>
      {!openTools && <ToolSettings node={node} tool={capability.tool} capability={capability} />}
      {!openTools && <details className="run-detail">
        <summary>技术详情</summary>
        <div className="runner-evidence">
          {capability.version && <code>{capability.version}</code>}
          {capability.protocol && <small>协议：{capability.protocol}</small>}
          <small>结构化输出：{capability.structured ? '支持' : '未声明'} · 取消：{capability.cancel ? '支持' : '未声明'} · 独立评审：{capability.review ? '支持' : '未声明'}</small>
          <small>只读：{capability.read_only ? '支持' : '未声明'} · 恢复：{capability.resume ? '支持' : '未声明'}</small>
          {capability.tool === 'dsh' ? <DSHDiscovery node={node} capability={capability} stale={reportStale}/> : capability.detail && <small>{capability.detail}</small>}
        </div>
      </details>}
    </div>)}
    {!openTools && node.tools?.filter(saved => !tools.some(tool => tool.tool === saved.tool)).map(saved =>
      <div className="runner-tool" key={saved.tool}>
        <strong>{saved.tool}</strong> <small>未收到工具报告</small>
        <ToolSettings node={node} tool={saved.tool} />
      </div>)}
    {!openTools && <FormalExecutionDiagnostic node={node} client={localClient ? diagnosticClient : undefined} refresh={refresh} canStart={!stale}/>}
    {!openTools && dshWindows(node) && localClient && refresh && <LocalDSHConfig client={localClient} refresh={refresh}/>}
    {!passed && !openTools && <p className="hold">请检查本机工具安装、启动路径和登录状态，再核对最新探测报告。</p>}
    {openTools && tools.length > 4 && <button className="text-button" onClick={openTools}>另有 {tools.length - 4} 个工具 →</button>}
    <p className="runner-caption">版本探测无法确认登录、执行权限或任务分配。</p>
  </section>;
}

export function RunnerIdentity({ node, stale }: Props) {
  return <aside className="overview-hosts">
    <header><h2><Icon name="code" size={18} />{stale ? '上次节点记录' : '本机节点'}</h2></header>
    <dl className="facts">
      <dt>节点名称</dt><dd>{node.name}</dd>
      <dt>平台</dt><dd>{platformLabel(node.platform)}</dd>
      <dt>并发容量</dt><dd>{node.capacity}</dd>
      <dt>最后上报</dt><dd>{time(node.last_seen)}</dd>
    </dl>
    <details className="run-detail"><summary>节点 ID</summary><code>{node.id}</code></details>
    <p className="runner-caption">需要调整工具或接入设置时，把节点 ID 交给 Owner 在中心核对。</p>
  </aside>;
}
