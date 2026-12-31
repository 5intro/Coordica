import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { Candidate, Project } from '../api.generated';
import { ApiClient } from '../api/client';
import { centerSnapshot, centerProject } from '../test/connectionInfo';
import { nodeSnapshot } from '../test/nodeSnapshot';
import { PublicationSettings } from './PublicationSettings';
import { NodeDeliveryEvidence, type NodeDeliveryReceipt } from './NodeDelivery';

const project: Project = {
  ...centerProject, repository_url: 'https://github.com/example/project.git', paused: true,
  publication: { mode: 'github', required_checks: ['ci'] },
};
const node = { ...nodeSnapshot.node, id: 'node-own', name: '主责机', node_delivery_repository: 'example/project' };
const candidate: Candidate = {
  id: 'candidate-1', version: 1, baseline_version: 1, baseline_digest: 'fixture',
  task_id: 'task-1', source_run_id: 'run-1', authorization_version: 1, policy_version: 1,
  base: 'base', head: 'implementation', main: 'base', commit: 'fixed', state: 'reviewing', detail: '',
  protected: false, approved_commit: '', checks: [], created_at: '',
};
const receipt: NodeDeliveryReceipt = { node_id: node.id, phase: 'review_wait', head: 'fixed', self_review: true,
  checks: [{ name: 'test', passed: true, exit_code: 0, output: 'secret output must not appear', duration_seconds: 1 }],
  pull_request_number: 19 };
const snapshot = { ...centerSnapshot, project, nodes: [node] };
const refresh = () => undefined;

describe('project node delivery', () => {
  it('does not enable node mode on a server without affirmative capability', () => {
    const client = new ApiClient('fixture');
    render(<PublicationSettings project={project} nodes={[node]} client={client} refresh={refresh} />);
    expect((screen.getByLabelText('交付责任') as HTMLSelectElement).disabled).toBe(true);
    expect(screen.getByText(/当前中心未报告自主交付能力/)).toBeTruthy();
  });

  it('allows saving explicit node mode before qualifying node comes online', async () => {
    const client = new ApiClient('fixture');
    const write = vi.spyOn(client, 'write').mockResolvedValue({ ...project, version: 2 });
    render(<PublicationSettings project={project} nodeDeliverySupported nodes={[]} client={client} refresh={refresh} />);
    fireEvent.change(screen.getByLabelText('交付责任'), { target: { value: 'node' } });
    expect(screen.getByText(/暂无配对节点/)).toBeTruthy();
    expect(screen.getByText(/不回退为中心代传/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '保存发布方式' }));
    await waitFor(() => expect(write).toHaveBeenCalledWith('/project/publication', {
      expected_version: project.version, policy: { mode: 'github', delivery_mode: 'node', required_checks: ['ci'] },
    }));
  });

  it('shows matching, absent and revoked reports as evidence, not permission', () => {
    render(<PublicationSettings project={project} nodeDeliverySupported nodes={[
      node, { ...node, id: 'old', node_delivery_repository: undefined }, { ...node, id: 'revoked', revoked: true },
      { ...node, id: 'different', node_delivery_repository: 'other/project' },
    ]} client={new ApiClient('fixture')} refresh={refresh} />);
    fireEvent.change(screen.getByLabelText('交付责任'), { target: { value: 'node' } });
    expect(screen.getByText(/node-own.*实际权限与连通性待中心核验/)).toBeTruthy();
    expect(screen.getByText(/old.*未报告适用配置/)).toBeTruthy();
    expect(screen.getByText(/revoked.*授权已撤销/)).toBeTruthy();
    expect(screen.getByText(/different.*报告仓库与项目不符/)).toBeTruthy();
    expect(screen.queryByLabelText(/token|凭据/i)).toBeNull();
  });

  it('requires explicit switch away from node when choosing Git', () => {
    render(<PublicationSettings project={project} nodeDeliverySupported client={new ApiClient('fixture')} refresh={refresh} />);
    fireEvent.change(screen.getByLabelText('交付责任'), { target: { value: 'node' } });
    fireEvent.change(screen.getByLabelText('发布方式'), { target: { value: 'git' } });
    expect((screen.getByRole('button', { name: '保存发布方式' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText(/请保留 GitHub 或显式切换回中心/)).toBeTruthy();
  });

  it('renders exact-head自测自审 separately from current GitHub approval', () => {
    render(<NodeDeliveryEvidence candidate={{ ...candidate, node_delivery: receipt }} snapshot={snapshot} />);
    expect(screen.getByText(/节点已记录自审.*不替代 GitHub/)).toBeTruthy();
    expect(screen.getByText(/test · 通过/)).toBeTruthy();
    expect(screen.getByText(/等待中心核对 GitHub 检查与审查/)).toBeTruthy();
    expect(screen.queryByText(/secret output/)).toBeNull();
  });

  it('distinguishes remote permission, check failure and unknown stop without leaking raw text', () => {
    const { rerender } = render(<NodeDeliveryEvidence candidate={{ ...candidate, node_delivery: { ...receipt, wait_reason: 'remote_permission' } }} snapshot={snapshot} />);
    expect(screen.getByText(/GitHub 授权或权限不足/)).toBeTruthy();
    rerender(<NodeDeliveryEvidence candidate={{ ...candidate, node_delivery: { ...receipt, phase: 'failed', wait_reason: 'local_check_failed', quiescent: false } }} snapshot={snapshot} />);
    expect(screen.getByText(/主责节点自测未通过/)).toBeTruthy();
    expect(screen.getByText(/尚未确认停止，不允许重试/)).toBeTruthy();
    rerender(<NodeDeliveryEvidence candidate={{ ...candidate, node_delivery: { ...receipt, wait_reason: 'secret raw text' } }} snapshot={snapshot} />);
    expect(screen.getByText(/交付等待原因尚未核实/)).toBeTruthy();
    expect(screen.queryByText(/secret raw text/)).toBeNull();
  });

  it('offers an explicit retry only for a stopped failed exact candidate before remote delivery', () => {
    const retryTest = vi.fn();
    const failed = { ...receipt, phase: 'failed', quiescent: true, pull_request_number: undefined };
    const { rerender } = render(<NodeDeliveryEvidence candidate={{ ...candidate, node_delivery: failed }} snapshot={snapshot} retryTest={retryTest} />);
    fireEvent.click(screen.getByRole('button', { name: '重试主责节点自测' }));
    expect(retryTest).toHaveBeenCalledTimes(1);
    rerender(<NodeDeliveryEvidence candidate={{ ...candidate, node_delivery: { ...failed, quiescent: false } }} snapshot={snapshot} retryTest={retryTest} />);
    expect(screen.queryByRole('button', { name: '重试主责节点自测' })).toBeNull();
    rerender(<NodeDeliveryEvidence candidate={{ ...candidate, commit: 'later', node_delivery: failed }} snapshot={snapshot} retryTest={retryTest} />);
    expect(screen.queryByRole('button', { name: '重试主责节点自测' })).toBeNull();
  });

  it('does not present node merge receipt as integrated until independent readback', () => {
    const merged = { ...candidate, node_delivery: { ...receipt, phase: 'merged' } };
    const { rerender } = render(<NodeDeliveryEvidence candidate={merged} snapshot={snapshot} />);
    expect(screen.getByText(/尚未核对当前候选的最终合并证据/)).toBeTruthy();
    const fixedMerged = { ...merged, state: 'landed', pull_request: {
      number: 19, head: 'fixed', state: 'merged', merge_commit: 'merge',
      url: '', branch: 'task', base: 'base', ci: 'success', review: 'approved', checks: [], reviews: [],
      merge_ready: false, detail: '', synced_at: '',
    }};
    rerender(<NodeDeliveryEvidence candidate={fixedMerged} snapshot={snapshot} />);
    expect(screen.getByText(/中心已核对固定 PR 合并回执/)).toBeTruthy();
    rerender(<NodeDeliveryEvidence candidate={{ ...fixedMerged, commit: 'new-fixed' }} snapshot={snapshot} />);
    expect(screen.getByText(/历史或不匹配版本/)).toBeTruthy();
    expect(screen.queryByText(/中心已核对固定 PR 合并回执/)).toBeNull();
  });
});

describe('member delivery and Center final merge policy', () => {
  it('requires affirmative new capability in addition to legacy node delivery', () => {
    const { rerender } = render(<PublicationSettings project={project} nodeDeliverySupported
      client={new ApiClient('fixture')} refresh={refresh} />);
    expect(screen.queryByRole('option', { name: /成员自测交付/ })).toBeNull();
    const hybrid = { ...project, publication: { ...project.publication!, delivery_mode: 'node_center_merge' } };
    rerender(<PublicationSettings key="hybrid" project={hybrid} nodeDeliverySupported
      client={new ApiClient('fixture')} refresh={refresh} />);
    expect((screen.getByRole('option', { name: /成员自测交付/ }) as HTMLOptionElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: '保存发布方式' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText(/不会自动切换旧策略|不自动切换旧策略/)).toBeTruthy();
  });

  it('keeps existing node merge strategy until explicit Owner selection and confirmation', async () => {
    const legacy = { ...project, publication: { ...project.publication!, delivery_mode: 'node' } };
    const client = new ApiClient('fixture');
    const write = vi.spyOn(client, 'write').mockResolvedValue({ ...legacy, version: 2 });
    const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true);
    render(<PublicationSettings project={legacy} nodeDeliverySupported nodeCenterMergeSupported nodes={[node]} client={client} refresh={refresh} />);
    expect((screen.getByLabelText('交付责任') as HTMLSelectElement).value).toBe('node');
    expect(screen.getByText(/不会自动迁移/)).toBeTruthy();
    fireEvent.change(screen.getByLabelText('交付责任'), { target: { value: 'node_center_merge' } });
    expect(screen.getByText(/最终合并仅由 Center/)).toBeTruthy();
    expect(screen.getByText(/无合格复核节点则等待/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '保存发布方式' }));
    expect(write).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: '保存发布方式' }));
    await waitFor(() => expect(write).toHaveBeenCalledExactlyOnceWith('/project/publication', {
      expected_version: legacy.version, policy: { mode: 'github', delivery_mode: 'node_center_merge', required_checks: ['ci'] },
    }));
    confirm.mockRestore();
  });

  it('shows member delivery pending independent review without inventing merge success', () => {
    const hybrid = { ...snapshot, project: { ...project, publication: { ...project.publication!, delivery_mode: 'node_center_merge' } } };
    const { rerender } = render(<NodeDeliveryEvidence candidate={candidate} snapshot={hybrid} />);
    expect(screen.getByText(/仍无节点交付回执/)).toBeTruthy();
    rerender(<NodeDeliveryEvidence candidate={{ ...candidate, node_delivery: receipt }} snapshot={hybrid} />);
    expect(screen.getByText(/等待独立复核与中心核对 GitHub 检查/)).toBeTruthy();
    expect(screen.getByText(/节点已记录自审.*不替代 GitHub/)).toBeTruthy();
    expect(screen.queryByText(/中心已核对固定 PR 合并回执/)).toBeNull();
  });
});
