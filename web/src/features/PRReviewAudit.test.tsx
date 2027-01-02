import { fireEvent,render,screen,waitFor } from '@testing-library/react';
import { expect,it,vi } from 'vitest';
import { ApiClient } from '../api/client';
import { PRReviewAuditPane } from './PRReviewAudit';

it('shows current head-only provider proof, no formal approval, and a local request only',async()=>{
 const client=new ApiClient('token');const head='a'.repeat(40),base='b'.repeat(40);
 const audit={card_id:'pr_1',card_version:4,head,base,current_observation:true,next_step:'verify_provider_review_base',review_policy_met:false,formal_approvals_verified:0,approval_events_observed:1,provider_reports:[{provider:'codex',kind:'code_review',state:'success',head_proof_verified:true,base_proof_verified:false}],local_receipt_state:'same_node_self_check',issues:[],events:[],unlinked_inline_comments:0,human_request_available:true};
 const read=vi.spyOn(client,'read').mockResolvedValue(audit as never);
 const write=vi.spyOn(client,'write').mockImplementation(async()=>{read.mockResolvedValue({...audit,human_request_available:false,human_request:{state:'recorded_not_sent',at:'2027-01-02T00:00:00Z',reason:'review'}} as never);return {};});
 render(<PRReviewAuditPane client={client} cardID="pr_1" version={4}/>);
 expect(await screen.findByText(/审查 Base 未证实/)).toBeTruthy();
 expect(screen.getByText(/当前 Head 的批准事件：1；已验证当前比较、权限的正式批准：0/)).toBeTruthy();
 expect(screen.getByText(/同机回执，仅计自检/)).toBeTruthy();
 fireEvent.change(screen.getByLabelText('内部人工审查请求原因'),{target:{value:'review'}});
 fireEvent.click(screen.getByRole('button',{name:'记录人工审查请求（不发送 GitHub）'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith('/pr-inspection/pr_1/human-review-request',{expected_version:4,head,base,reason:'review'}));
 expect(await screen.findByText(/人工审查请求已记录（未外发、未派发）/)).toBeTruthy();
 expect(screen.queryByRole('button',{name:/合并|推送|返修任务/})).toBeNull();
});
