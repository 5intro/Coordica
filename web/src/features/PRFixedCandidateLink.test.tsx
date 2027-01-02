import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ApiClient } from '../api/client';
import { PRFixedCandidateLink } from './PRFixedCandidateLink';

it('confirms only the complete fixed candidate fence and never offers a repair or merge', async () => {
 const client=new ApiClient('fixture');
 const fence={card_id:'pr_1',card_version:3,project_id:'project',project_policy_version:2,repository_id:42,number:9,head:'a'.repeat(40),base:'b'.repeat(40),head_branch:'member/feature',base_branch:'main',task_id:'task_1',task_version:4,authorization_version:2,candidate_id:'candidate_1',candidate_version:7,source_run_id:'run_1',source_run_version:8,original_node_id:'node_1',binding_at:'2027-01-02T00:00:00Z',mode:'hosted_exact_binding'};
 const read=vi.spyOn(client,'read').mockResolvedValue({state:'linkable',reason:'核对',proposed:fence});
 const write=vi.spyOn(client,'write').mockResolvedValue({id:'prlink_1',fence,actor:'owner',confirmed_at:'2027-01-02T00:00:00Z'});
 const view=render(<PRFixedCandidateLink client={client} cardID="pr_1" cardVersion={3}/>);
 fireEvent.click(await screen.findByRole('button',{name:'确认此固定输入的只读关联'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith('/pr-inspection/pr_1/fixed-link',{expected:fence}));
 expect(screen.queryByRole('button',{name:/合并|推送|执行|返修任务/})).toBeNull();
 read.mockResolvedValue({state:'stale',reason:'输入已变'});
 view.rerender(<PRFixedCandidateLink client={client} cardID="pr_2" cardVersion={1}/>);
 await screen.findByText('输入已变');
 expect(screen.queryByRole('button',{name:'确认此固定输入的只读关联'})).toBeNull();
});
