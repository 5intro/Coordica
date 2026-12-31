import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ApiClient } from '../api/client';
import { nodeSnapshot } from '../test/nodeSnapshot';
import { NodeConfigure, preferenceStatus } from './NodeConfigure';

const node = { ...nodeSnapshot.node, tools: [], capabilities: [] };
it('saves an offline-node preference without claiming current support', async () => {
  const client = new ApiClient('owner');
  const write = vi.spyOn(client, 'write').mockResolvedValue({});
  render(<NodeConfigure node={node} client={client} refresh={vi.fn()}/>);
  fireEvent.click(screen.getByText('配置调度权限'));
  fireEvent.click(screen.getByLabelText(/提前保存期望/));
  fireEvent.change(screen.getByLabelText('期望工具 ID'), { target: { value: 'codex' } });
  fireEvent.click(screen.getByText('添加期望工具'));
  fireEvent.change(screen.getByLabelText('codex 期望模型 ID'), { target: { value: 'future-model' } });
  fireEvent.change(screen.getByLabelText('codex 期望思考强度'), { target: { value: 'ultra' } });
  fireEvent.click(screen.getByLabelText('codex enabled'));
  fireEvent.click(screen.getByLabelText('codex implement'));
  expect(screen.getByText(/codex · 等待工具上报/)).toBeTruthy();
  fireEvent.click(screen.getByText('保存节点配置'));
  await waitFor(() => expect(write).toHaveBeenCalledTimes(1));
  expect(write.mock.calls[0][1]).toMatchObject({save_unverified_preferences: true, tools: [{tool:'codex', model:'future-model', reasoning_effort:'ultra', enabled:true, implement:true}]});
});
it('reports current matching and mismatching capability without claiming live status', () => {
  const tool = { tool:'codex', model:'future-model', reasoning_effort:'ultra', enabled:true, implement:true, review:false };
  const cap = { ...nodeSnapshot.node.capabilities![0], tool:'codex', available:true, structured:true, cancel:true, model_discovery:'reported', models:[{id:'future-model',name:'Future',reasoning_efforts:['high']}] };
  expect(preferenceStatus({...node, capabilities:[cap]}, tool)).toContain('不会降低强度');
  expect(preferenceStatus({...node, capabilities:[{...cap, models:[{...cap.models[0],reasoning_efforts:['ultra']}]}]}, tool)).toContain('领取时重新核验');
});
