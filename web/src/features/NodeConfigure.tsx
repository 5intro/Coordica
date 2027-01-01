import { useState } from 'react';
import type { Node, NodeConfigureRequest, ToolScheduling } from '../api.generated';
import { ApiClient } from '../api/client';
import { Feedback, Field } from '../components/ui';
import { useAction } from '../hooks/useAction';
import { detectedHarness } from './management';

export function preferenceStatus(node: Node, tool: ToolScheduling): string {
  const report = node.capabilities?.find((c) => c.tool === tool.tool);
  if (node.revoked) return '节点已撤销';
  if (!report) return '等待工具上报';
  if (!report.available || !report.structured || !report.cancel) return '工具未满足执行要求';
  if (!tool.model && !tool.reasoning_effort) return '沿用项目或兼容默认配置';
  if (report.model_discovery !== 'reported') return '等待模型目录核验';
  const model = report.models?.find((m) => m.id === tool.model);
  if (!model) return '期望模型未获支持，不会改用其他模型';
  if (tool.reasoning_effort && !model.reasoning_efforts?.includes(tool.reasoning_effort)) return '期望思考强度未获支持，不会降低强度';
  return '最近上报支持此配置；领取时重新核验';
}

export function NodeConfigure({ node, client, refresh }: { node: Node; client: ApiClient; refresh: () => void }) {
  const [draft, setDraft] = useState<NodeConfigureRequest>();
  const [newTool, setNewTool] = useState('');
  const [error, setError] = useState('');
  const action = useAction(refresh);
  function open() {
    const tools = [...new Set([...(node.capabilities ?? []).filter(detectedHarness).map((c) => c.tool), ...(node.tools ?? []).map((t) => t.tool)])].map((tool) => (node.tools ?? []).find((t) => t.tool === tool) ?? { tool, enabled: false, implement: false, review: false });
    setDraft({ expected_version: node.version, name: node.name, capacity: node.capacity, draining: node.draining, disabled_new_work: node.disabled_new_work, tools });
    setNewTool('');
    setError('');
  }
  if (!draft) return <button className="text-button" onClick={open}>配置调度权限</button>;
  const tools = draft.tools ?? [];
  function editTool(id: string, patch: Partial<ToolScheduling>) {
    setDraft((current) => current && ({ ...current, tools: (current.tools ?? []).map((t) => t.tool === id ? { ...t, ...patch } : t) }));
  }
  function addTool() {
    const id = newTool.trim();
    if (!id || tools.some((t) => t.tool === id)) { setError('请输入尚未添加的工具 ID。'); return; }
    setDraft((current) => current && ({ ...current, tools: [...(current.tools ?? []), { tool: id, enabled: false, implement: false, review: false }] }));
    setError('');
    setNewTool('');
  }
  return <><button className="text-button" onClick={open}>重新打开配置</button><form className="panel node-config" onSubmit={(e) => {
    e.preventDefault();
    if (draft.expected_version !== node.version) { setError('节点版本已变化，请重新打开配置并核对。'); return; }
    if (!draft.name.trim() || ![1, 2].includes(draft.capacity)) { setError('名称不能为空，容量必须为 1 或 2。'); return; }
    setError('');
    void action.execute(() => client.write(`/nodes/${encodeURIComponent(node.id)}/configure`, draft),
      draft.save_unverified_preferences ? '期望配置已保存；实际领取仍须核验能力。' : '节点配置请求已完成。').then((ok) => { if (ok) setDraft(undefined); });
  }}>
    <h3>{node.name} · v{draft.expected_version}</h3><Feedback {...action} error={error || action.error} />
    <button type="button" className="text-button" onClick={refresh}>刷新节点版本</button>
    <p>能力事实来自节点报告；以下是 Owner 调度权限。排空、禁用新工作或撤销均不表示进程停止。</p>
    <Field label="节点名称"><input value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} /></Field>
    <Field label="节点容量"><input type="number" value={Number.isNaN(draft.capacity) ? '' : draft.capacity} onChange={(e) => setDraft({ ...draft, capacity: e.target.valueAsNumber })} /></Field>
    {(['draining', 'disabled_new_work'] as const).map((key) => <Field key={key} label={key === 'draining' ? '排空' : '禁用新工作'}><input type="checkbox" checked={draft[key]} onChange={(e) => setDraft({ ...draft, [key]: e.target.checked })} /></Field>)}
    <Field label="提前保存期望 Agent 配置（无需当前能力报告）"><input type="checkbox" checked={!!draft.save_unverified_preferences} onChange={(e) => setDraft({ ...draft, save_unverified_preferences: e.target.checked })}/></Field>
    <p className="muted">这不是能力认证。节点未上线或报告不匹配时，保留原配置；任务领取时重新核验，不会静默替换。</p>
    {draft.save_unverified_preferences && <div className="actions"><Field label="期望工具 ID"><input value={newTool} onChange={(e) => setNewTool(e.target.value)} placeholder="codex / dsh / claude" /></Field><button type="button" className="secondary" onClick={addTool}>添加期望工具</button></div>}
    {tools.map((tool) => <fieldset key={tool.tool}><legend>{tool.tool} · {preferenceStatus(node, tool)}</legend>
      {(['enabled', 'implement', 'review'] as const).map((key) => <Field key={key} label={`${tool.tool} ${key}`}><input type="checkbox" checked={tool[key]} onChange={(e) => editTool(tool.tool, { [key]: e.target.checked })} /></Field>)}
      {draft.save_unverified_preferences && <>
        <Field label={`${tool.tool} 期望模型 ID`}><input value={tool.model ?? ''} onChange={(e) => editTool(tool.tool, { model: e.target.value })}/></Field>
        <Field label={`${tool.tool} 期望思考强度`}><input value={tool.reasoning_effort ?? ''} onChange={(e) => editTool(tool.tool, { reasoning_effort: e.target.value })}/></Field>
      </>}
    </fieldset>)}
    <button className="primary" disabled={action.busy || node.revoked}>保存节点配置</button><button type="button" className="secondary" onClick={() => setDraft(undefined)}>关闭配置</button>
  </form></>;
}
