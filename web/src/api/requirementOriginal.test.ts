// @vitest-environment node
import { afterEach, expect, it, vi } from 'vitest';
import { ApiClient } from './client';
import { importProblem, importRequirement, readOriginal, verifiedOriginal } from './requirementOriginal';

afterEach(() => { vi.unstubAllGlobals(); });

const original = {
  filename: '说明.MD', content_revision: 1, size_bytes: 33,
  sha256: '7b0ed9954d235f26b14be1a2c1029350470e363b12b2e53c1cedcb006a5f4c6e',
};
const content_base64 = '77u/IyDot6/nur/lm74NCuWFrOW8gOekuuS+i+OAgg0K';

it('previews strict UTF-8 but hashes and downloads exactly the original BOM and CRLF bytes', async () => {
  const file = new File(['\uFEFF# 路线图\r\n公开示例。\r\n'], original.filename);
  const selected = await readOriginal(file);
  expect(selected).toEqual({ filename: file.name, preview: '# 路线图\n公开示例。\n', size: 33, content_base64 });
  const reply = { requirement_id: 'req_one', original, content_base64 };
  const download = await verifiedOriginal(reply, 'req_one', original);
  expect(await download.arrayBuffer()).toEqual(await file.arrayBuffer());
  for (const wrong of [
    { ...reply, requirement_id: 'req_two' },
    { ...reply, original: { ...original, content_revision: 2 } },
    { ...reply, original: { ...original, filename: '同名.txt' } },
    { ...reply, content_base64: 'AAAA' + content_base64.slice(4) },
    { ...reply, content_base64: content_base64.slice(4) },
  ]) await expect(verifiedOriginal(wrong, 'req_one', original)).rejects.toThrow(/停止下载/);
});

it('bounds original bytes, filename, edited UTF-8 content and title character count independently', async () => {
  const bytes = new Uint8Array(65536).fill(65);
  expect((await readOriginal(new File([bytes], '试验.txt'))).size).toBe(65536);
  for (const file of [
    new File([bytes, '1'], '说明.md'), new File(['\uFEFF\r\n '], '空.md'),
    new File(['a\0b'], '非文本.txt'), new File([new Uint8Array([0xc3, 0x28])], '错误.txt'),
    ...['.md', '说明.pdf', '../说明.md', 'a:b.txt', 'a\u202E.md', '试'.repeat(85) + '.md'].map(name => new File(['说明'], name)),
  ]) await expect(readOriginal(file)).rejects.toThrow();
  expect(importProblem('😀'.repeat(200), 'a'.repeat(65536))).toBe('');
  expect(importProblem('😀'.repeat(201), '说明')).toMatch(/200/);
  expect(importProblem('标题', '文'.repeat(21846))).toMatch(/64 KiB/);
});

it('only retries an unconfirmed import with the same key for the same project, bytes and edited text', async () => {
  const fetcher = vi.fn().mockImplementation(() => Promise.resolve(Response.json({ id: 'mismatch' })));
  vi.stubGlobal('fetch', fetcher);
  const client = new ApiClient('owner');
  const input = { project_id: 'sample', title: '说明', body: '可编辑需求', filename: original.filename, content_base64 };
  for (const value of [input, { ...input, project_id: 'other' }, { ...input, content_base64: 'YQ==' }, { ...input, body: '新要求' }]) {
    await expect(importRequirement(client, value)).rejects.toThrow(/回执未确认/);
  }
  fetcher.mockResolvedValueOnce(Response.json({ title: input.title, body: input.body, id: 'req_sample', content_revision: 1 }));
  await expect(importRequirement(client, input)).resolves.toMatchObject({ id: 'req_sample' });
  const keys = fetcher.mock.calls.map(([, init]) => init.headers['Idempotency-Key']);
  expect(new Set(keys.slice(0, 4)).size).toBe(4);
  expect(keys[4]).toBe(keys[0]);
});
