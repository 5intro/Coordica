import { afterEach, describe, expect, it, vi } from 'vitest';
import { LocalClient } from './localClient';
import { nodeSnapshot, localRun } from '../test/nodeSnapshot';

afterEach(() => vi.unstubAllGlobals());

describe('local Runner client', () => {
  it('accepts mode-only metadata and the optional same-machine center link', async () => {
    const fetch = vi.fn().mockResolvedValueOnce(new Response(JSON.stringify({ mode: 'runner' })))
      .mockResolvedValueOnce(new Response(JSON.stringify({ mode: 'runner', center_console_url: 'http://127.0.0.1:8080' })));
    vi.stubGlobal('fetch', fetch);
    const client = new LocalClient();
    expect(await client.info()).toEqual({ mode: 'runner' });
    expect(await client.info()).toEqual({ mode: 'runner', center_console_url: 'http://127.0.0.1:8080' });
    expect(new Headers(fetch.mock.calls[0][1].headers).has('Authorization')).toBe(false);
  });

  it('uses only the node-scoped local endpoint without sending a browser credential', async () => {
    const fetch = vi.fn().mockResolvedValue(new Response(JSON.stringify(nodeSnapshot)));
    vi.stubGlobal('fetch', fetch);
    const snapshot = await new LocalClient().snapshot();
    expect(snapshot.node.id).toBe('node_local');
    expect(fetch.mock.calls[0][0]).toBe('/api/v1/local/state');
    expect(new Headers(fetch.mock.calls[0][1].headers).has('Authorization')).toBe(false);
  });

  it('distinguishes an unresponsive local Runner from a reachable Runner reporting a Center outage', async () => {
    const fetch = vi.fn().mockRejectedValueOnce(new TypeError('fetch failed'))
      .mockResolvedValueOnce(new Response(JSON.stringify({ code: 'center_unavailable', message: '暂时无法连接中心，请稍后重试' }), { status: 502 }));
    vi.stubGlobal('fetch', fetch);
    const client = new LocalClient();
    await expect(client.snapshot()).rejects.toThrow(/本机 Runner 工作台未响应。.*Owner 核对配对状态/);
    await expect(client.snapshot()).rejects.toThrow('暂时无法连接中心，请稍后重试');
    expect(fetch).toHaveBeenCalledTimes(2);
  });

  it.each([
    { runs: [localRun, { ...localRun, id: 'run_other', node_id: 'node_other' }] },
    { requirements: [{ id: 'req_local', source_node_id: 'node_other', state: 'withdrawn', created_at: '' }] },
  ])('rejects another node’s work instead of displaying an expanded center snapshot', async (foreignRecords) => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ ...nodeSnapshot, ...foreignRecords }))));
    await expect(new LocalClient().snapshot()).rejects.toThrow('不属于此节点');
  });

  it.each([
    ['a network failure', () => Promise.reject(new TypeError('connection interrupted'))],
    ['invalid JSON', () => Promise.resolve(new Response('connection interrupted'))],
    ['a 502 response', () => Promise.resolve(new Response(JSON.stringify({ code: 'internal', message: 'unknown' }), { status: 502 }))],
  ])('guides exact retry after %s', async (_failure, lostReceipt) => {
    const requirement = { id: 'req_local', version: 1, title: '新增搜索', body: '支持按名称搜索', source_node_id: 'node_local', created_at: '' };
    const fetch = vi.fn().mockImplementationOnce(lostReceipt)
      .mockResolvedValueOnce(new Response(JSON.stringify(requirement)));
    vi.stubGlobal('fetch', fetch);
    const client = new LocalClient();
    const proposal = { title: requirement.title, body: requirement.body };
    await expect(client.submitRequirement(proposal)).rejects.toThrow(/未收到提交回执。.*本机提交记录.*保持原文不变.*重新加载会清空表单/);
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(await client.submitRequirement(proposal)).toEqual(requirement);
    const first = new Headers(fetch.mock.calls[0][1].headers);
    const second = new Headers(fetch.mock.calls[1][1].headers);
    expect(first.get('Idempotency-Key')).toBeTruthy();
    expect(first.get('Idempotency-Key')).toBe(second.get('Idempotency-Key'));
    expect(fetch.mock.calls[0][1].body).toBe(fetch.mock.calls[1][1].body);
    expect(first.get('X-Coordica-Local')).toBe('1');
    expect(second.has('Authorization')).toBe(false);
  });

  it('shows a definitive rejection without suggesting an exact retry', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(
      JSON.stringify({ code: 'invalid_body', message: '需求正文不能为空。' }), { status: 400 },
    )));
    await expect(new LocalClient().submitRequirement({ title: '新增搜索', body: '' }))
      .rejects.toThrow('需求正文不能为空。');
  });
});
