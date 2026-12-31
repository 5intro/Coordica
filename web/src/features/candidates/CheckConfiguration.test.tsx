import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { Candidate, Project, Run, Snapshot, Task } from '../../api.generated';
import { ApiClient } from '../../api/client';
import { emptyPhaseB } from '../../test/phaseB';
import { localRun, localTask } from '../../test/nodeSnapshot';
import { CheckConfiguration, pythonNoBytecode } from './CheckConfiguration';

const project: Project = { id: 'p', version: 9, policy_version: 2, test_policy_version: 3, name: 'fixture',
  repository_url: 'fixture', target_branch: 'main', paused: true, used_seconds: 0, reserved_seconds: 0,
  protected_paths: ['protected/**'], checks: [{ name: 'unit', command: 'python', args: ['-m', 'unittest'], timeout_seconds: 20,
    required_paths: ['tests/**'], output_paths: ['build/**'] }], created_at: '' };
const task: Task = { ...localTask, id: 'task-1', version: 8, current_run_id: '', current_candidate_id: 'candidate-1',
  state: 'awaiting_integration', hold_reason: 'check_configuration' };
const candidate: Candidate = { id: 'candidate-1', version: 4, task_id: task.id, source_run_id: 'implement-1',
  baseline_version: task.baseline_version, baseline_digest: task.baseline_digest, authorization_version: task.authorization_version,
  policy_version: project.policy_version, base: 'B', head: 'H', main: 'M', commit: 'fixed-C', state: 'rejected',
  detail: 'undeclared check outputs: tests/__pycache__/test.pyc', protected: false, approved_commit: '',
  check_plan: { policy_version: 3, digest: 'fixture', checks: project.checks }, checks: [
    { name: 'unit', passed: true, exit_code: 0, output: 'OK', duration_seconds: 1 }], created_at: '' };
const run: Run = { ...localRun, id: 'check-1', task_id: task.id, candidate_id: candidate.id, kind: 'validation',
  base: candidate.commit, policy_version: candidate.policy_version, authorization_version: task.authorization_version,
  generation: task.generation, state: 'failed', quiescent: true, failure_kind: 'check_outputs', detail: candidate.detail,
  check_plan_digest: candidate.check_plan!.digest, finished_at: '2026-10-11T05:00:01Z' };
function fixture(overrides: Partial<Snapshot> = {}) {
  const snapshot = { ...emptyPhaseB, api_version: 'v1', project, tasks: [task], requirements: [], runs: [run], candidates: [candidate],
    nodes: [], events: [], check_parameter_revision_supported: true, ...overrides } as Snapshot;
  const client = new ApiClient('fixture');
  return { snapshot, candidate, client, refresh: vi.fn() };
}
describe('fixed candidate check configuration recovery', () => {
  it('proposes only Python -B and keeps all other check data unchanged', () => {
    const checks = project.checks!;
    const other = { ...checks[0], name: 'other', command: 'node' };
    expect(pythonNoBytecode([...checks, other])).toEqual([{ ...checks[0], args: ['-B', '-m', 'unittest'] }, other]);
    expect(pythonNoBytecode(pythonNoBytecode(checks))).toEqual(pythonNoBytecode(checks));
    const py = { ...checks[0], command: 'C:\\Python\\py.exe', args: ['-3.12', '-m', 'unittest'] };
    expect(pythonNoBytecode([py])).toEqual([{ ...py, args: ['-3.12', '-B', '-m', 'unittest'] }]);
    for (const selector of ['-3.12-64', '-V:3.12', '-V:PythonCore/3.12']) {
      const selected = { ...py, args: [selector, '-m', 'unittest'] };
      expect(pythonNoBytecode([selected])).toEqual([{ ...selected, args: [selector, '-B', '-m', 'unittest'] }]);
    }
    for (const selector of ['-V:invalid?selector', '-3.12-unknown', '--list', 'install']) {
      const selected = { ...py, args: [selector] };
      expect(pythonNoBytecode([selected])).toEqual([selected]);
    }
  });
  it('distinguishes exit 0 from the output block and explicitly saves only parameter revision', async () => {
    const props = fixture();
    const write = vi.spyOn(props.client, 'write').mockResolvedValue({ ...project, test_policy_version: 4 });
    vi.spyOn(window, 'confirm').mockReturnValue(true);
    render(<CheckConfiguration {...props} />);
    expect(screen.getByText(/即使检查命令以 exit 0/)).toBeTruthy();
    expect(screen.getByText(/undeclared check outputs/)).toBeTruthy();
    expect((screen.getByRole('button', { name: '重新验证原固定候选' }) as HTMLButtonElement).disabled).toBe(true);
    expect(write).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: '确认 Python -B 参数修订' }));
    await waitFor(() => expect(write).toHaveBeenCalledWith('/project/check-parameters',
      { expected_version: project.version, checks: pythonNoBytecode(project.checks!), protected_paths: project.protected_paths }));
  });
  it('retries only the original fixed candidate after newer policy and resume', async () => {
    const props = fixture({ project: { ...project, paused: false, test_policy_version: 4, checks: pythonNoBytecode(project.checks!) } });
    const write = vi.spyOn(props.client, 'write').mockResolvedValue({ ...task, hold_reason: '' });
    vi.spyOn(window, 'confirm').mockReturnValue(true);
    render(<CheckConfiguration {...props} />);
    fireEvent.click(screen.getByRole('button', { name: '重新验证原固定候选' }));
    await waitFor(() => expect(write).toHaveBeenCalledWith('/tasks/task-1/retry-checks', { expected_version: task.version }));
    expect(screen.queryByRole('button', { name: '确认 Python -B 参数修订' })).toBeNull();
  });
  it('still allows the narrow correction after an unrelated newer suite policy version', () => {
    const props = fixture({ project: { ...project, test_policy_version: 4 } });
    render(<CheckConfiguration {...props} />);
    expect((screen.getByRole('button', { name: '确认 Python -B 参数修订' }) as HTMLButtonElement).disabled).toBe(false);
  });
  it.each([{ runs: [] }, { runs: [{ ...run, quiescent: false }] }, { runs: [{ ...run, generation: 99 }] }, { runs: [{ ...run, check_plan_digest: 'wrong' }] }, { runs: [{ ...run, finished_at: undefined }] }])('does not allow reverify without exact stopped current Run', ({ runs }) => {
    const props = fixture({ runs: runs as Run[], project: { ...project, paused: false, test_policy_version: 4 } });
    render(<CheckConfiguration {...props} />);
    expect(screen.queryByRole('button', { name: '重新验证原固定候选' })).toBeNull();
  });
  it('does not expose mutation on old Center or fake success', () => {
    const props = fixture();
    delete (props.snapshot as Snapshot & { check_parameter_revision_supported?: boolean }).check_parameter_revision_supported;
    render(<CheckConfiguration {...props} />);
    expect(screen.queryByRole('button', { name: '确认 Python -B 参数修订' })).toBeNull();
    expect(screen.queryByRole('button', { name: '重新验证原固定候选' })).toBeNull();
  });
});
