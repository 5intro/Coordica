import { useState, type FormEvent } from 'react';
import type { Node, Requirement, Snapshot, Task } from '../api.generated';
import { MAX_INITIAL_TASK_REPAIRS, MAX_INITIAL_TASK_RETRIES, MAX_OWNER_TASK_REPAIRS, MAX_OWNER_TASK_RETRIES } from '../api.generated';
import { ApiClient } from '../api/client';
import { Feedback, Field, lines, platformLabel } from '../components/ui';
import { nodeIdentity, type ShareSnapshot, type SharedTask } from './WorkShares';
import { deliveryMode } from './NodeDelivery';
import { invalidMergeRole, RoutingFieldsEditor, type RoutingFields, type RoutingSnapshot } from './TaskRouting';
import { ScopePreviewPanel, useScopePreview, type ScopePreviewSnapshot } from './ScopePreview';
import { useAction } from '../hooks/useAction';
import { type ArtifactType, type DeliveryOutcomeSnapshot } from './DeliveryOutcome';
import { scopeLines, scopeInputHint } from './taskScopeInput';

export function TaskForm({ requirements, tasks, nodes, snapshot, client, refresh, onCreated, onCancel }: { requirements: Requirement[]; tasks: Task[]; nodes: Node[]; snapshot: ScopePreviewSnapshot & RoutingSnapshot & ShareSnapshot & DeliveryOutcomeSnapshot & Pick<Snapshot, 'planning_document' | 'automation'> & Partial<Pick<Snapshot, 'runs' | 'test_suites' | 'codex_pilot_routing' | 'project'>>; client: ApiClient; refresh: () => void; onCreated: (id: string) => void; onCancel: () => void }) {
  const action = useAction(refresh);
  const [pathsText, setPathsText] = useState('');
  const preview = useScopePreview(client, pathsText);
  const [routing, setRouting] = useState<RoutingFields>({});
  const [pilotNode, setPilotNode] = useState('');
  const [repairs, setRepairs] = useState(String(MAX_INITIAL_TASK_REPAIRS));
  const [retries, setRetries] = useState(String(MAX_INITIAL_TASK_RETRIES));
  const [shareID, setShareID] = useState('');
  const [parentID, setParentID] = useState('');
  const [artifactType, setArtifactType] = useState<ArtifactType>('implementation');
  const artifactSupported=snapshot.delivery_outcome_supported===true;
  const artifactInvalid=!artifactSupported && artifactType==='document';
  const shares = snapshot.work_shares;
  const parent = tasks.find((task) => task.id === parentID) as SharedTask | undefined;
  const effectiveShare = parent?.work_share_id || shareID;
  const shareMode = Boolean(shares?.length);
  const routingEnabled = snapshot.task_lifecycle_routing === true;
  const inheritedDevelopment = (parent as (SharedTask & RoutingFields) | undefined)?.development_node_id || shares?.find(share => share.id === effectiveShare && share.confirmed)?.node_id || '';
  const mergeEnabled = Boolean(snapshot.project && deliveryMode(snapshot.project) === 'node');
  const routingInvalid = invalidMergeRole(routing.merge_node_id, mergeEnabled, routing.development_node_id || inheritedDevelopment);
  const pilotEnabled = !routingEnabled && !shareMode && snapshot.codex_pilot_routing && (!snapshot.planning_document || snapshot.automation.development_tool === 'codex');
  const pilotNodes = nodes.filter((node) => !node.revoked && !node.draining && !node.disabled_new_work
    && (!node.scheduling_configured || node.tools?.some((tool) => tool.tool === 'codex' && tool.enabled && tool.implement))
    && node.capabilities?.some((capability) => capability.tool === 'codex' && capability.available && capability.structured && capability.cancel));
  const pinned = Boolean(pilotNode) && !shareMode;
  const countValid = (raw: string, maximum: number) => raw.trim() !== '' && Number.isInteger(Number(raw)) && Number(raw) >= 0 && Number(raw) <= maximum;
  const repairsInvalid = !pinned && !countValid(repairs, MAX_INITIAL_TASK_REPAIRS);
  const retriesInvalid = !pinned && !countValid(retries, MAX_INITIAL_TASK_RETRIES);
  const initialCountHint = (maximum: number, ownerMaximum: number) => '新建须为 0 至 ' + maximum + '（已用 0）。新任务与 Leader 提案使用有限初始额度；保存草稿后可在任务详情「调整预算」，由 Owner 单独批准最多 ' + ownerMaximum + ' 次。';
  const pilotSelectionInvalid = pinned && (!pilotEnabled || !pilotNodes.some((node) => node.id === pilotNode));
  const tools = [...new Set(nodes.filter((node) => !node.revoked).flatMap((node) => (node.capabilities ?? [])
    .filter((capability) => capability.available && capability.structured && capability.cancel)
    .map((capability) => capability.tool)))].sort();
  const failedRuns = (snapshot.runs ?? []).filter((run) => run.kind === 'verification' && run.state === 'failed');
  const hasGoal = Boolean(snapshot.planning_document);
  const developmentTool = snapshot.automation.development_tool;
  const toolHint = hasGoal
    ? `当前目标的实现工具由中心设置固定为 ${developmentTool || '未配置'}。${tools.includes(developmentTool) ? '节点能力报告不代表已获授权或可立即执行，执行前置条件仍由中心检查。' : '等待未撤销节点报告该工具可用并支持结构化协议与取消；中心允许时可先保存草稿，执行前置条件仍由中心检查。'}`
    : '从节点报告的可用工具中选择；节点尚未上线时也可填写工具名称保存草稿。';
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault(); const data = new FormData(event.currentTarget);
    if ((hasGoal && !developmentTool) || artifactInvalid || pilotSelectionInvalid || routingInvalid || repairsInvalid || retriesInvalid || (snapshot.scope_preview_supported && preview.blocked)) return;
    const body: Pick<Task, 'title' | 'description' | 'acceptance' | 'allowed_paths' | 'hot_resources' | 'requirement_ids' | 'dependencies' | 'tool' | 'budget_seconds' | 'max_run_seconds' | 'max_repairs' | 'max_retries' | 'test_run_id' | 'codex_pilot_node_id'> & {artifact_type?: ArtifactType} = {
      title: String(data.get('title')).trim(), description: String(data.get('description')).trim(), acceptance: String(data.get('acceptance')).trim(),
      allowed_paths: scopeLines(String(data.get('paths'))), hot_resources: lines(String(data.get('resources'))),
      requirement_ids: data.getAll('requirements').map(String), dependencies: data.getAll('dependencies').map(String),
      tool: pinned ? 'codex' : hasGoal ? developmentTool : String(data.get('tool')), budget_seconds: Math.round(Number(data.get('budget')) * 3600), max_run_seconds: Math.round(Number(data.get('run_budget')) * 60),
      test_run_id: String(data.get('test_run_id') ?? ''), max_repairs: pinned ? 0 : Number(repairs), max_retries: pinned ? 0 : Number(retries),
      ...(artifactSupported ? {artifact_type:artifactType} : {}),
      ...(pinned ? { codex_pilot_node_id: pilotNode } : {}),
      ...(routingEnabled ? routing : {}),
      ...(shareMode && effectiveShare ? { work_share_id: effectiveShare } : {}),
      ...(shareMode && parentID ? { parent_task_id: parentID } : {}),
    };
    await action.execute(async () => { const task = await client.write<Task>('/tasks', body); onCreated(task.id); }, '任务已保存为草稿；批准与执行前置条件由中心检查。');
  }
  const pilotField = (pilotEnabled || pinned) && <Field label="Codex 内测执行主机" hint="固定首次实现的领取节点。领取后保留结果，失败需要人工查看。">
    <select name="codex_pilot_node_id" value={pilotNode} onChange={(event) => setPilotNode(event.target.value)}>
      <option value="">按现有规则分配</option>
      {pilotSelectionInvalid && <option value={pilotNode} disabled>所选主机不可用</option>}
      {pilotEnabled && pilotNodes.filter((node) => node.id !== pilotNode || !pilotSelectionInvalid).map((node) => <option key={node.id} value={node.id}>{node.name} · {platformLabel(node.platform)}</option>)}
    </select>
  </Field>;
  return <form className="panel form-stack" onSubmit={submit}><div className="subheading"><h2>新任务</h2><button type="button" className="text-button" onClick={onCancel}>取消</button></div><Field label="任务标题"><input name="title" required autoFocus /></Field><Field label="关联失败测试（可选）" hint="修复仍是普通代码任务，保存草稿不自动批准。"><select name="test_run_id"><option value="">不关联失败测试</option>{failedRuns.map((run) => <option key={run.id} value={run.id}>{snapshot.test_suites?.find((suite) => suite.id === run.test_report?.suite_id)?.name || '历史套件'} · {run.test_report?.commit.slice(0, 12) || '提交未记录'}</option>)}</select></Field><Field label="目标与非目标"><textarea name="description" required rows={4} /></Field><Field label="可观察验收条件"><textarea name="acceptance" required rows={3} /></Field>{(artifactSupported || artifactInvalid) && <Field label="交付类型" hint="只按任务契约选择，不根据路径或标题猜测。纯文档可以是合法产物，仍须满足授权与独立验收。"><select name="artifact_type" value={artifactType} onChange={e=>setArtifactType(e.target.value as ArtifactType)}><option value="implementation">实现（含代码及配套文档）</option><option value="document" disabled={!artifactSupported}>纯文档交付</option></select></Field>}{artifactInvalid && <p className="hold" role="alert">中心当前不支持显式文档交付，不能按其他类型保存。请恢复兼容版本，或明确重新选择实现类型。</p>}{shareMode && <><Field label="父任务（可选）" hint="子任务默认继承父任务主责份额。"><select value={parentID} onChange={(e) => setParentID(e.target.value)}><option value="">无父任务</option>{tasks.filter((task) => task.state !== 'cancelled').map((task) => <option key={task.id} value={task.id}>{task.title} · {task.id}</option>)}</select></Field>
    <Field label="工作份额" hint="未分配或未绑定时保留等待，不会自动改派。"><select disabled={Boolean(parent?.work_share_id)} value={effectiveShare} onChange={(e) => setShareID(e.target.value)}><option value="">未分配（等待 Owner）</option>{shares?.map((share) => <option key={share.id} value={share.id}>{share.title} · {nodeIdentity(share.node_id, nodes)}</option>)}</select></Field></>}{routingEnabled && <RoutingFieldsEditor nodes={nodes} value={routing} change={setRouting} mergeEnabled={mergeEnabled} inheritedDevelopment={inheritedDevelopment} />}<div className="form-grid">{pilotField}<Field label="实现工具" hint={toolHint}>{pinned ? <input key="pilot-tool" name="tool" required readOnly value="codex" /> : hasGoal ? <input key="goal-tool" name="tool" required readOnly value={developmentTool} /> : <input key="discovered-tool" name="tool" list="discovered-tools" required defaultValue={tools[0] ?? ''} autoComplete="off" />}<datalist id="discovered-tools">{(hasGoal ? tools.filter((tool) => tool === developmentTool) : tools).map((tool) => <option key={tool} value={tool} />)}</datalist></Field><Field label="允许修改的路径" hint={scopeInputHint}><textarea name="paths" required rows={3} placeholder="web/src/**" value={pathsText} onChange={e => setPathsText(e.target.value)} /></Field>{snapshot.scope_preview_supported && <ScopePreviewPanel preview={preview} />}<Field label="热点资源" hint="一行一个标识，普通路径无需排他。"><textarea name="resources" rows={2} /></Field><Field label="可选累计额度（小时，0 为不限）"><input name="budget" type="number" max="8760" min="0" step="0.1" defaultValue="0" required /></Field><Field label="可选开发限时（分钟，0 为默认）"><input name="run_budget" type="number" max="10080" min="0" defaultValue="0" required /></Field>{!pinned && <><Field label="自动修复轮数" hint={initialCountHint(MAX_INITIAL_TASK_REPAIRS, MAX_OWNER_TASK_REPAIRS)}><input name="repairs" type="number" min="0" max={MAX_INITIAL_TASK_REPAIRS} step="1" value={repairs} aria-invalid={repairsInvalid} onChange={event => setRepairs(event.target.value)} required /></Field>{repairsInvalid && <p className="hold" role="alert">自动修复轮数超出新建范围：0 至 {MAX_INITIAL_TASK_REPAIRS} 的整数。请先设置有限初始额度，再由 Owner 调整。</p>}<Field label="瞬态重试次数" hint={initialCountHint(MAX_INITIAL_TASK_RETRIES, MAX_OWNER_TASK_RETRIES)}><input name="retries" type="number" min="0" max={MAX_INITIAL_TASK_RETRIES} step="1" value={retries} aria-invalid={retriesInvalid} onChange={event => setRetries(event.target.value)} required /></Field>{retriesInvalid && <p className="hold" role="alert">瞬态重试次数超出新建范围：0 至 {MAX_INITIAL_TASK_RETRIES} 的整数。请先设置有限初始额度，再由 Owner 调整。</p>}</>}{pinned && <p className="muted">Codex 内测单次实现任务固定修复 0 轮、重试 0 次，不允许扩额。</p>}</div>{requirements.length > 0 && <fieldset className="selection-set"><legend>关联需求</legend>{requirements.map((item) => <label className="checkbox" key={item.id}><input name="requirements" type="checkbox" value={item.id} />{item.title}</label>)}</fieldset>}{tasks.filter((task) => task.state !== 'cancelled').length > 0 && <fieldset className="selection-set"><legend>前置任务</legend>{tasks.filter((task) => task.state !== 'cancelled').map((task) => <label className="checkbox" key={task.id}><input name="dependencies" type="checkbox" value={task.id} />{task.title}</label>)}</fieldset>}<Feedback {...action} /><div className="form-footer"><small>创建不等于批准，执行权限由中心检查。</small><button className="primary" disabled={action.busy || (hasGoal && !developmentTool) || artifactInvalid || pilotSelectionInvalid || routingInvalid || repairsInvalid || retriesInvalid || Boolean(snapshot.scope_preview_supported && preview.blocked)}>{action.busy ? '正在保存…' : '保存草稿'}</button></div></form>;
}
