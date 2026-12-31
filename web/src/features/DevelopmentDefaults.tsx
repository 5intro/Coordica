import { useState } from 'react';
import type { AutomationSettings, Capability, Node } from '../api.generated';
import { Field } from '../components/ui';
import { leaderModelLabel } from './initialization/leaderLabels';

export function developmentCapabilities(nodes: Node[]): Capability[] {
  const tools = new Map<string, Capability>();
  for (const node of nodes) {
    if (node.revoked) continue;
    for (const cap of node.capabilities ?? []) {
      if (!cap.available || !cap.structured || !cap.cancel || cap.model_discovery !== 'reported') continue;
      const previous = tools.get(cap.tool);
      const models = new Map((previous?.models ?? []).map((model) => [model.id, model]));
      for (const model of cap.models ?? []) models.set(model.id, model);
      tools.set(cap.tool, { ...cap, models: [...models.values()] });
    }
  }
  return [...tools.values()];
}

export function DevelopmentDefaults({ settings, nodes, disabled, onChange }: {
  settings: AutomationSettings; nodes: Node[]; disabled: boolean;
  onChange: (settings: AutomationSettings) => void;
}) {
  const [manual, setManual] = useState(false);
  const tools = developmentCapabilities(nodes);
  const tool = tools.find((cap) => cap.tool === settings.development_tool);
  const model = tool?.models?.find((item) => item.id === settings.development_model);
  return <fieldset disabled={disabled} className="development-defaults">
    <legend>默认开发 Agent</legend>
    <button type="button" className="secondary" onClick={() => setManual(!manual)}>{manual ? '从主机报告选择' : '手动填写期望工具与模型'}</button>
    {manual ? <>
      <Field label="期望开发工具"><input value={settings.development_tool} onChange={event => onChange({ ...settings, development_tool: event.target.value })} /></Field>
      <Field label="期望开发模型"><input value={settings.development_model} onChange={event => onChange({ ...settings, development_model: event.target.value })} /></Field>
    </> : <>
    <Field label="默认开发工具"><select value={settings.development_tool} onChange={(event) => {
      const selected = tools.find((cap) => cap.tool === event.target.value);
      if (selected?.models?.[0]) onChange({ ...settings, development_tool: selected.tool, development_model: selected.models[0].id });
    }}>
      {!tool && <option value={settings.development_tool}>{settings.development_tool}（当前未报告）</option>}
      {tools.filter((cap) => cap.models?.length).map((cap) => <option key={cap.tool} value={cap.tool}>{cap.tool}</option>)}
    </select></Field>
    <Field label="默认开发模型"><select value={settings.development_model}
      onChange={(event) => onChange({ ...settings, development_model: event.target.value })}>
      {!model && <option value={settings.development_model}>{leaderModelLabel(settings.development_model)}（当前未报告）</option>}
      {tool?.models?.map((item) => <option key={item.id} value={item.id}>{leaderModelLabel(item.id, tool.models ?? [])}</option>)}
    </select></Field>
    </>}
    <p className="muted" role="status">{model ? '已存在匹配的主机能力报告。' : '期望配置尚无匹配主机；可先保存，实际派发前仍需核实能力。'}</p>
    <p className="muted">Agent 管理中的明确模型与强度设置优先，已派出运行保留原参数。不匹配不会自动降档。</p>
  </fieldset>;
}
