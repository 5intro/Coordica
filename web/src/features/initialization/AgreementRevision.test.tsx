import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ApiClient } from '../../api/client';
import { readyInitialization } from '../../test/initialization';
import { preparationSnapshot } from '../../test/preparation';
import { useAction } from '../../hooks/useAction';
import { AgreementRevision } from './AgreementRevision';
it('shows a diff and submits only an explicitly reviewed revision against the exact old baseline', async () => {
  const client = new ApiClient('fixture-owner');
  const write = vi.spyOn(client, 'write').mockResolvedValue({});
  const current = { ...readyInitialization, status: 'initialized', approved_version: readyInitialization.version,
    approved_digest: readyInitialization.digest, approved_baseline: readyInitialization.result!.baseline };
  function Fixture() {
    return <AgreementRevision current={current} project={{ ...preparationSnapshot.project!, paused: true }} client={client}
      action={useAction(() => undefined)} stale={false} />;
  }
  render(<Fixture />);
  fireEvent.click(screen.getByRole('button', { name: '编辑协作约定' }));
  fireEvent.change(screen.getByLabelText('代码与接口约定'), { target: { value: '新版约定' } });
  fireEvent.change(screen.getByLabelText('修订原因'), { target: { value: '原因' } });
  expect(screen.getByText('修订前：')).toBeTruthy();
  expect(screen.getByText('修订后：')).toBeTruthy();
  const submit = screen.getByRole('button', { name: '确认修订' });
  expect(submit).toHaveProperty('disabled', true);
  fireEvent.click(screen.getByRole('checkbox'));
  expect(submit).toHaveProperty('disabled', false);
  fireEvent.click(submit);
  await waitFor(() => expect(write).toHaveBeenCalledWith('/initialization/revise-agreement', {
    expected_version: current.version, digest: current.digest,
    baseline: { ...current.approved_baseline, conventions: '新版约定' }, reason: '原因',
  }));
});
