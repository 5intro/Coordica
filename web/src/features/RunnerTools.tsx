import type { Node } from '../api.generated';
import { Icon } from '../components/material/icons';
import { platformLabel, time } from '../components/ui';

type Props = { node: Node; stale: boolean; openTools?: () => void };

export function RunnerTools({ node, stale, openTools }: Props) {
  const tools = node.capabilities ?? [];
  const passed = tools.filter(item => item.available).length;
  const label = stale ? '上次工具探测' : '工具能力与诊断';
  return <section className="overview-hosts runner-tools">
    <header>
      <h2><Icon name="agents" size={18} />{label} <span>{tools.length ? `${passed} / ${tools.length} 通过` : '未上报'}</span></h2>
      {openTools && <button className="text-button" onClick={openTools}>详情 →</button>}
    </header>
    {tools.length === 0 && <p className="overview-empty">尚未报告 Agent 工具能力。</p>}
    {(openTools ? tools.slice(0, 4) : tools).map(capability => <div className="runner-tool" key={capability.tool}>
      <div className="overview-host-title">
        <strong>{capability.tool}</strong>
        <small>{capability.protocol}</small>
        <span className={capability.available ? 'available' : 'muted'}>{capability.available ? '探测可用' : '探测不可用'}</span>
      </div>
      {!openTools && <details className="run-detail">
        <summary>技术详情</summary>
        <div className="runner-evidence">
          {capability.version && <code>{capability.version}</code>}
          {capability.protocol && <small>协议：{capability.protocol}</small>}
          <small>结构化输出：{capability.structured ? '支持' : '未声明'} · 取消：{capability.cancel ? '支持' : '未声明'} · 独立评审：{capability.review ? '支持' : '未声明'}</small>
          <small>只读：{capability.read_only ? '支持' : '未声明'} · 恢复：{capability.resume ? '支持' : '未声明'}</small>
          {capability.detail && <small>{capability.detail}</small>}
        </div>
      </details>}
    </div>)}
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
