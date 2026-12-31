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

  it('diagnoses a local discovery failure without assuming a remote Center outage', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('fetch failed')));
    await expect(new LocalClient().info()).rejects.toThrow('本机工作台服务未响应。');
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

  const nodeID = nodeSnapshot.node.id;
  const proposal = { title: '新增搜索', body: '支持按名称搜索' };
  const requirement = { ...proposal, id: 'req_local', version: 1, source_node_id: nodeID, created_at: '2026-12-05T00:00:00Z' };
  it.each([
    ['a network failure', () => Promise.reject(new TypeError('connection interrupted'))],
    ['invalid JSON', () => Promise.resolve(new Response('connection interrupted'))],
    ['a 502 response', () => Promise.resolve(new Response(JSON.stringify({ code: 'internal', message: 'unknown' }), { status: 502 }))],
  ])('guides exact retry after %s', async (_failure, lostReceipt) => {
    const fetch = vi.fn().mockImplementationOnce(lostReceipt)
      .mockResolvedValueOnce(new Response(JSON.stringify(requirement)));
    vi.stubGlobal('fetch', fetch);
    const client = new LocalClient();
    await expect(client.submitRequirement(proposal, nodeID)).rejects.toThrow(/未收到提交回执。.*本机提交记录.*保持原文不变.*重新加载会清空表单/);
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(await client.submitRequirement(proposal, nodeID)).toEqual(requirement);
    const first = new Headers(fetch.mock.calls[0][1].headers);
    const second = new Headers(fetch.mock.calls[1][1].headers);
    expect(first.get('Idempotency-Key')).toBeTruthy();
    expect(first.get('Idempotency-Key')).toBe(second.get('Idempotency-Key'));
    expect(fetch.mock.calls[0][1].body).toBe(fetch.mock.calls[1][1].body);
    expect(first.get('X-Coordica-Local')).toBe('1');
    expect(second.has('Authorization')).toBe(false);
  });

  it.each([
    { id: ' ' }, { version: 2 }, { title: '其他需求' }, { created_at: '' }, { created_at: '0001-01-01T00:00:00Z' },
    { content_revision: 2 }, { state: 'withdrawn' },
  ])('treats a mismatched creation receipt as unconfirmed: %o', async (mismatch) => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json({ ...requirement, ...mismatch })));
    await expect(new LocalClient().submitRequirement(proposal, nodeID)).rejects.toMatchObject({ code: 'requirement_receipt_unconfirmed' });
  });

  it('requires a known node before sending a proposal', async () => {
    const fetch = vi.fn();
    vi.stubGlobal('fetch', fetch);
    await expect(new LocalClient().submitRequirement(proposal, ' ')).rejects.toMatchObject({ code: 'incompatible_response' });
    expect(fetch).not.toHaveBeenCalled();
  });

  it('matches Center whitespace trimming without changing the request', async () => {
    const input = { title: '\u0085新增搜索', body: '\uFEFF保留开头字符\u0085' };
    const saved = { ...requirement, body: '\uFEFF保留开头字符', created_at: '2026-12-05T00:00:00.123456789Z' };
    const fetch = vi.fn().mockResolvedValueOnce(Response.json(saved));
    vi.stubGlobal('fetch', fetch);
    expect(await new LocalClient().submitRequirement(input, nodeID)).toEqual(saved);
    expect(JSON.parse(fetch.mock.calls[0][1].body)).toEqual(input);
  });

  it('keeps an unconfirmed key scoped to its node and retires it only after confirmation', async () => {
    const other = { ...requirement, id: 'req_other', source_node_id: 'node_other' };
    const next = { ...requirement, id: 'req_next' };
    const fetch = vi.fn().mockResolvedValueOnce(Response.json({}))
      .mockResolvedValueOnce(Response.json(other))
      .mockResolvedValueOnce(Response.json({ ...requirement, state: 'active', content_revision: 1 }, { status: 201 }))
      .mockResolvedValueOnce(Response.json(next));
    vi.stubGlobal('fetch', fetch);
    const client = new LocalClient();
    await expect(client.submitRequirement(proposal, nodeID)).rejects.toMatchObject({ code: 'requirement_receipt_unconfirmed' });
    expect(await client.submitRequirement(proposal, other.source_node_id)).toEqual(other);
    expect(await client.submitRequirement(proposal, nodeID)).toMatchObject(requirement);
    expect(await client.submitRequirement(proposal, nodeID)).toEqual(next);

    expect(fetch).toHaveBeenCalledTimes(4);
    const keys = fetch.mock.calls.map(([, init]) => {
      expect(JSON.parse(init.body)).toEqual(proposal);
      return new Headers(init.headers).get('Idempotency-Key');
    });
    expect(keys.every(Boolean)).toBe(true);
    expect(keys[1]).not.toBe(keys[0]);
    expect(keys[2]).toBe(keys[0]);
    expect(keys[3]).not.toBe(keys[0]);
  });

  it('shows a definitive rejection without suggesting an exact retry', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(
      JSON.stringify({ code: 'invalid_body', message: '需求正文不能为空。' }), { status: 400 },
    )));
    await expect(new LocalClient().submitRequirement({ title: '新增搜索', body: '' }, nodeID))
      .rejects.toThrow('需求正文不能为空。');
  });
});

describe('Runner scope in mixed versions', () => {
  const task = { ...nodeSnapshot.tasks![0], id: 'only-assigned', assigned_node_id: nodeSnapshot.node.id };
  const workbench = { documents: [], reviews: [], tests: [] };
  const snapshot = { ...nodeSnapshot, tasks: [task, ...nodeSnapshot.tasks!], assigned_task_ids: [task.id], workbench };
  const candidate = { id: 'candidate', task_id: localRun.task_id, commit: 'fixed', state: 'reviewing' };
  const counts = { ...candidate, passed: 2, failed: 1 };

  it('recognizes a confirmed assignment without implying an execution or a candidate', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json(snapshot)));
    expect(await new LocalClient().snapshot()).toEqual(snapshot);
  });

  it.each([
    { tasks: [{ ...task, assigned_node_id: 'other' }] },
    { assigned_task_ids: ['missing'] },
    { node: { ...snapshot.node, revoked: true } },
    { workbench: { ...workbench, reviews: [{ ...candidate, task_id: task.id }] } },
    { workbench: { ...workbench, tests: [counts] } },
    { workbench: { ...workbench, reviews: [candidate], tests: [{ ...counts, commit: 'wrong' }] } },
    { workbench: { ...workbench, tests: [{ ...counts, id: localRun.id, failed: -1 }] } },
    { workbench: { ...workbench, shared_documents: [{ id: 'private', node_id: 'other', version: 1, digest: 'f'.repeat(64), title: 't', body: 'b' }] } },
  ])('rejects an inconsistent assignment or receipt %#', async patch => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json({ ...snapshot, ...patch })));
    await expect(new LocalClient().snapshot()).rejects.toHaveProperty('name', 'ApiError');
  });
});

it('uses only loopback DSH configuration endpoints and validates exact override receipt',async()=>{
 const client=new LocalClient();
 const executable='C:\\My Tools\\dsh.exe';
 const status={override:executable,resolved_path:'',source:'explicit',code:'explicit_unavailable',status:'pending',can_configure:true};
 const fetch=vi.fn().mockResolvedValueOnce(new Response(JSON.stringify(status),{status:200}))
 .mockResolvedValueOnce(new Response(JSON.stringify(status),{status:200}));
 vi.stubGlobal('fetch',fetch);
 await client.dshCli();
 await client.configureDSHCLI(executable);
 expect(fetch.mock.calls[0][0]).toBe('/api/v1/local/dsh-cli');
 expect(fetch.mock.calls[1][0]).toBe('/api/v1/local/dsh-cli');
 expect(fetch.mock.calls[1][1]).toMatchObject({method:'POST',body:JSON.stringify({executable}),headers:{'X-Coordica-Local':'1'}});
 expect(fetch.mock.calls[1][1].headers.Authorization).toBeUndefined();
});
