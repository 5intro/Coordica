import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { ApiClient } from '../api/client';
import { Requirements } from './Requirements';

afterEach(() => {
  vi.unstubAllGlobals();
  window.history.replaceState(null, '', '/');
});

const requirement = { id: 'req_other', title: '样例', body: '已有需求', version: 2, content_revision: 2, created_at: '' };
const setup = (client = new ApiClient('owner')) => {
  window.history.replaceState(null, '', '/#requirements?id=req_other');
  const props = { projectID: 'project_one', client, refresh: vi.fn(), requirements: [requirement] };
  const view = render(<Requirements {...props} />);
  fireEvent.click(screen.getByRole('button', { name: '记录需求 ＋' }));
  return { ...view, props, save: screen.getByRole('button', { name: '保存需求' }) };
};

// jsdom does not implement File.arrayBuffer yet. The Node suite also reads a real File.
function choose(bytes: Uint8Array<ArrayBuffer>, read = () => Promise.resolve(bytes.buffer)) {
  const file = Object.assign(new File([bytes], '样例.md'), { arrayBuffer: read });
  fireEvent.change(screen.getByLabelText(/导入规划书/), { target: { files: [file] } });
}

it('previews locally, retains an unconfirmed draft and selects the exact imported ID only after a matching receipt', async () => {
  const fetcher = vi.fn().mockRejectedValueOnce(new TypeError('disconnected'))
    .mockResolvedValueOnce(Response.json({ id: 'req_imported', title: '样例', body: '人工修改\n', content_revision: 1 }));
  vi.stubGlobal('fetch', fetcher);
  const { save } = setup();
  choose(new TextEncoder().encode('\uFEFF初稿\r\n'));
  expect(await screen.findByLabelText(/规划书原件预览/)).toHaveProperty('value', '初稿\n');
  const body = screen.getByLabelText('原始需求与成功条件');
  expect(body).toHaveProperty('value', '初稿\n');
  fireEvent.change(body, { target: { value: '人工修改\n' } });
  expect(fetcher).not.toHaveBeenCalled();
  fireEvent.click(save);
  fireEvent.click(save);
  expect(await screen.findByRole('alert')).toHaveProperty('textContent', expect.stringContaining('原样重试'));
  expect(fetcher).toHaveBeenCalledTimes(1);
  expect(body).toHaveProperty('value', '人工修改\n');
  expect(screen.getByLabelText(/规划书原件预览/)).toHaveProperty('value', '初稿\n');
  const [url, init] = fetcher.mock.calls[0];
  expect(url).toBe('/api/v1/requirements/import');
  expect(JSON.parse(init.body)).toEqual({
    project_id: 'project_one', title: '样例', body: '人工修改\n', filename: '样例.md', content_base64: '77u/5Yid56i/DQo=',
  });
  fireEvent.click(save);
  await screen.findByText('需求和规划书原件已保存。');
  expect(window.location.hash).toBe('#requirements?id=req_imported');
  expect(fetcher).toHaveBeenCalledTimes(2);
  expect(fetcher.mock.calls[1][1]).toMatchObject({ body: init.body, headers: init.headers });
});

it('rejects malformed text without silently creating a plain requirement, discards stale previews and scopes drafts by project', async () => {
  const client = new ApiClient('owner');
  const write = vi.spyOn(client, 'write');
  const { props, rerender, save } = setup(client);
  const body = screen.getByLabelText('原始需求与成功条件');
  fireEvent.change(screen.getByLabelText('需求标题'), { target: { value: '手写标题' } });
  fireEvent.change(body, { target: { value: '手写内容' } });
  choose(new Uint8Array([0xff]));
  await screen.findByText(/无法解码规划书/);
  expect(save).toHaveProperty('disabled', true);
  fireEvent.submit(save.closest('form')!);
  expect(write).not.toHaveBeenCalled();
  let finish!: (buffer: ArrayBuffer) => void;
  const older = new TextEncoder().encode('先选');
  choose(older, () => new Promise(resolve => { finish = resolve; }));
  choose(new TextEncoder().encode('后选'));
  await screen.findByDisplayValue('后选');
  await act(async () => finish(older.buffer));
  expect(screen.getByLabelText(/规划书原件预览/)).toHaveProperty('value', '后选');
  expect(body).toHaveProperty('value', '手写内容');
  expect(screen.getByLabelText('需求标题')).toHaveProperty('value', '手写标题');
  rerender(<Requirements {...props} projectID="project_two" />);
  expect(screen.queryByLabelText(/规划书原件预览/)).toBeNull();
  expect(screen.getByLabelText('原始需求与成功条件')).toHaveProperty('value', '');
  expect(write).not.toHaveBeenCalled();
});

it('reads metadata on demand and refuses a download for a different requirement with the same filename', async () => {
  const client = new ApiClient('owner');
  const original = { filename: '样例.md', content_revision: 1, size_bytes: 1, sha256: 'a'.repeat(64) };
  const read = vi.spyOn(client, 'read').mockResolvedValueOnce({ requirement, original })
    .mockResolvedValueOnce({ requirement_id: 'req_different', original, content_base64: 'YQ==' });
  render(<Requirements projectID="one" client={client} refresh={vi.fn()} requirements={[requirement]} />);
  expect(read).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('核对规划书原件'));
  const download = await screen.findByRole('button', { name: '下载原件' });
  expect(read).toHaveBeenCalledTimes(1);
  expect(screen.getByText(original.sha256)).toBeTruthy();
  expect(screen.getByText(/随第 1 版导入/)).toBeTruthy();
  fireEvent.click(download);
  await waitFor(() => expect(screen.getByRole('alert').textContent).toMatch(/停止下载/));
  expect(read).toHaveBeenLastCalledWith('/requirements/req_other/original', expect.any(AbortSignal));
});

it.each([1, 2])('only offers the original on a deep link to its actual import revision (v%i)', async revision => {
  const client = new ApiClient('owner');
  const original = { filename: '参考.txt', content_revision: 1, size_bytes: 6, sha256: 'b'.repeat(64) };
  const requested = { ...requirement, content_revision: revision, body: '所选版本的正文' };
  const read = vi.spyOn(client, 'read').mockResolvedValue({ requirement, original, revisions: [{ requirement: requested }] });
  window.history.replaceState(null, '', '/#requirements?id=req_other&revision=' + revision);
  render(<Requirements projectID="one" client={client} refresh={vi.fn()} requirements={[requirement]} />);
  await screen.findByText(requested.body);
  expect(!!screen.queryByRole('button', { name: '下载原件' })).toBe(revision === 1);
  expect(read).toHaveBeenCalledTimes(1);
  expect(read).toHaveBeenCalledWith('/requirements/req_other?before=' + (revision + 1), expect.any(AbortSignal));
});
