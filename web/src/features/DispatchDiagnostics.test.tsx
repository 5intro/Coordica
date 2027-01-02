import { render, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import type { DispatchAssessment, NodeDispatchDiagnostics } from '../api.generated';
import { DispatchHostStatus, DispatchTaskStatus, dispatchTaskHeadline } from './DispatchDiagnostics';

const reason = (kind: string, code: string, text: string): DispatchAssessment => ({
  kind, code, reason:text, next_step:'核对原授权', node_id:'local'
});
const hold = reason('implement','delivery_held','原交付部分完成、受阻或证据待核验');
const status: NodeDispatchDiagnostics = {
  node_id:'local', implementable:0,reviewable:0,
  claim_stage:reason('claim','no_work','没有本节点可领取的待办'),
  approval_stage:reason('approval','enabled','Leader 自动审批已启用'),
  planning_stage:[reason('planning','no_goal','没有已批准且已入场的目标')],
  reasons:[{code:hold.code,reason:hold.reason,next_step:hold.next_step,count:1}]
};
it('shows independently enabled approval but no initial work or continuous goal',()=>{
  const v=render(<DispatchHostStatus status={status}/>);
  expect(screen.getByText(/本节点当前可领取预检：0 项/)).toBeTruthy();
  expect(screen.getByText('合法提案自动审批')).toBeTruthy();
  expect(screen.getByText(/没有已批准且已入场的目标/)).toBeTruthy();
  v.rerender(<DispatchHostStatus status={status} stale/>);
  expect(screen.queryByText(/本节点当前可领取预检/)).toBeNull();
});
it('never labels a held delivery ready based on the raw task state',()=>{
  expect(dispatchTaskHeadline([hold])).toBe(hold.reason);
  render(<DispatchTaskStatus assessments={[hold]} raw="ready"/>);
  expect(screen.getByRole('heading',{name:hold.reason})).toBeTruthy();
  expect(screen.getByText('ready')).toBeTruthy();
});
