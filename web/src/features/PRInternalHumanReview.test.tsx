import {fireEvent,render,screen,waitFor,within} from '@testing-library/react';
import {describe,expect,it,vi} from 'vitest';
import type {ApiClient} from '../api/client';
import {PRInternalHumanReview} from './PRInternalHumanReview';
const projectID='project_a',repositoryID=42,policyVersion=2,configVersion=3,cardID='pr_card',cardVersion=5,head='a'.repeat(40),base='b'.repeat(40);
const props={projectID,repositoryID,policyVersion,configVersion,cardID,cardVersion,head,base,enabled:true};
const api=(read:ReturnType<typeof vi.fn>,write:ReturnType<typeof vi.fn>)=>({read,write} as unknown as ApiClient);
const empty={card_id:cardID,card_version:cardVersion,version:0,project_id:projectID,repository_id:repositoryID,policy_version:policyVersion,config_version:configVersion,head,base,record_available:true,events:[],formal_github_approval:false,independent_execution_verified:false,state:'no_current_internal_opinion'};
const event={id:'prhumanreview_'+'c'.repeat(64),card_id:cardID,card_version:cardVersion,project_id:projectID,repository_id:repositoryID,number:9,policy_version:policyVersion,config_version:configVersion,head,base,version:1,previous_version:0,actor:'owner',kind:'approve',note:'核对当前比较',created_at:new Date().toISOString(),source:'internal_owner_opinion'};
const save=()=>screen.getByRole('button',{name:'保存内部意见'}) as HTMLButtonElement;
async function fill(){await waitFor(()=>expect((screen.getByRole('textbox',{name:'内部审查说明'}) as HTMLTextAreaElement).disabled).toBe(false));fireEvent.change(screen.getByRole('combobox',{name:'内部意见类型'}),{target:{value:'approve'}});fireEvent.change(screen.getByRole('textbox',{name:'内部审查说明'}),{target:{value:'核对当前比较'}});fireEvent.click(screen.getByRole('checkbox'));}
describe('Owner internal human review',()=>{
 it('requires explicit confirmation and submits only the exact current scope',async()=>{
  const read=vi.fn().mockResolvedValueOnce(empty).mockResolvedValue({...empty,version:1,current_decision:event,events:[event],state:'internal_opinion_only'}),write=vi.fn().mockResolvedValue(event);
  render(<PRInternalHumanReview client={api(read,write)} {...props}/>);
  expect(save().disabled).toBe(true);expect(write).not.toHaveBeenCalled();await fill();expect(save().disabled).toBe(false);fireEvent.click(save());
  await waitFor(()=>expect(write).toHaveBeenCalledTimes(1));
  expect(write.mock.calls[0][0]).toBe('/pr-inspection/pr_card/internal-human-review');
  expect(write.mock.calls[0][1]).toEqual({expected_card_version:5,expected_version:0,project_id:projectID,repository_id:42,policy_version:2,config_version:3,head,base,kind:'approve',note:'核对当前比较'});
  expect(await screen.findByText(/已保存内部人工意见/)).toBeTruthy();expect(await screen.findByText('当前已记录的内部意见')).toBeTruthy();
  expect(screen.getByText(/不是 GitHub APPROVED/)).toBeTruthy();
 });
 it('clears confirmation on head/version change and shows previous decision as stale',async()=>{
  const newHead='d'.repeat(40),read=vi.fn().mockResolvedValueOnce(empty).mockResolvedValue({...empty,head:newHead,card_version:6,version:1,previous_decision:event,events:[event],state:'previous_opinion_stale'}),write=vi.fn(),client=api(read,write);
  const v=render(<PRInternalHumanReview client={client} {...props}/>);await fill();expect(save().disabled).toBe(false);
  v.rerender(<PRInternalHumanReview client={client} {...props} head={newHead} cardVersion={6}/>);
  expect(await screen.findByText(/之前的意见（当前比较已失效/)).toBeTruthy();expect(save().disabled).toBe(true);expect((screen.getByRole('checkbox') as HTMLInputElement).checked).toBe(false);expect(write).not.toHaveBeenCalled();
 });
 it('rejects apparent external approval and mismatched receipt',async()=>{
  const read=vi.fn().mockResolvedValue({...empty,formal_github_approval:true}),write=vi.fn();
  const v=render(<PRInternalHumanReview client={api(read,write)} {...props}/>);expect(await screen.findByRole('alert')).toBeTruthy();expect(save().disabled).toBe(true);expect(write).not.toHaveBeenCalled();v.unmount();
  const okRead=vi.fn().mockResolvedValue(empty),badWrite=vi.fn().mockResolvedValue({...event,head:'d'.repeat(40)});
  render(<PRInternalHumanReview client={api(okRead,badWrite)} {...props}/>);await fill();fireEvent.click(save());expect(await screen.findByRole('alert')).toBeTruthy();expect(screen.queryByText(/已保存内部人工意见/)).toBeNull();expect(save().disabled).toBe(true);
 });
 it('shows older history by cursor without turning a comment into a decision',async()=>{
  const comment={...event,id:'prhumanreview_'+'e'.repeat(64),kind:'comment',note:'较新的评论',version:2,previous_version:1};
  const latest={...empty,version:2,current_decision:event,events:[comment],next:99,state:'internal_opinion_only'};
  const read=vi.fn().mockImplementation((path:string)=>Promise.resolve(path.includes('before=')?{...latest,events:[event],next:undefined}:latest)),write=vi.fn();
  render(<PRInternalHumanReview client={api(read,write)} {...props}/>);
  await screen.findByText('当前已记录的内部意见');const history=screen.getByText(/不可改写的意见历史/).parentElement!;
  fireEvent.click(screen.getByText(/不可改写的意见历史/));fireEvent.click(within(history).getByRole('button',{name:'载入更早意见'}));
  await waitFor(()=>expect(within(history).getByText('核对当前比较')).toBeTruthy());expect(within(history).getByText('较新的评论')).toBeTruthy();expect(read.mock.calls.some(c=>c[0].endsWith('?before=99'))).toBe(true);expect(write).not.toHaveBeenCalled();
 });
});
