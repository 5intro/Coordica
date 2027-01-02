import {fireEvent,render,screen,waitFor} from '@testing-library/react';
import {describe,expect,it,vi} from 'vitest';
import type {ApiClient} from '../api/client';
import {PRMaterialPreparation,PRPrincipalAssociation} from './PROwnerPreparation';
const projectID='project_a',repositoryID=42,projectVersion=4,policyVersion=2,configVersion=3,cardID='pr_card',cardVersion=5,head='a'.repeat(40),base='b'.repeat(40);
const scope={projectID,repositoryID,projectVersion,policyVersion,configVersion};
const pair={cardID,cardVersion,head,base};
const api=(read:ReturnType<typeof vi.fn>,write:ReturnType<typeof vi.fn>)=>({read,write} as unknown as ApiClient);
const entry=(path:string)=>({path,status:'modified',source_oid:'c'.repeat(40),source_sha256:'d'.repeat(64),diff_sha256:'e'.repeat(64),source_bytes:4,diff_bytes:5});
const manifest={id:'pr_material_'+'f'.repeat(64),project_id:projectID,project_version:projectVersion,policy_version:policyVersion,config_version:configVersion,repository_id:repositoryID,card_id:cardID,card_version:cardVersion,head,base,complete:true,entries:[entry('src/a.ts'),entry('tests/a.test.ts')]};
const nodeID='node_a';
const observedScope={project_id:projectID,repository_id:repositoryID,project_policy_version:policyVersion,config_version:configVersion,node_id:nodeID};
const now=new Date().toISOString(),future=new Date(Date.now()+120000).toISOString();
const observation={scope:observedScope,account_id:11,receipt_id:'receipt_a',observed_at:now,valid_until:future,current:true};
const ledger={node_id:nodeID,card_id:cardID,project_id:projectID,repository_id:repositoryID,state:'unconfirmed',author_relation:'same_account',shared_observed_account:true,independent_execution_verified:false,current_observation:observation};
const binding={scope:observedScope,account_id:11,version:1,confirmed_receipt_id:'receipt_a',confirmed_at:now,expires_at:future,revoked:false};
const record={card_id:cardID,binding,updated_at:now,reason:'fixture'};
describe('Owner fixed material',()=>{
 it('explicitly confirms every fixed path and preserves complete versus partial',async()=>{
  const write=vi.fn().mockResolvedValue({...manifest,complete:false,entries:[entry('src/a.ts'),{path:'tests/a.test.ts',failure:'incomplete_file_evidence'}]});
  render(<PRMaterialPreparation client={api(vi.fn(),write)} {...scope} {...pair} files={['src/a.ts','tests/a.test.ts']} enabled/>);
  const button=screen.getByRole('button',{name:'准备固定材料清单'}) as HTMLButtonElement;
  expect(button.disabled).toBe(true);expect(write).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('checkbox'));fireEvent.click(button);
  await screen.findByText(/部分材料未核实/);
  expect(write).toHaveBeenCalledTimes(1);expect(write.mock.calls[0][0]).toBe('/pr-inspection/pr_card/material');
  expect(write.mock.calls[0][1]).toEqual({expected_version:5,head,base,paths:['src/a.ts','tests/a.test.ts']});
  expect(screen.getByText(/incomplete_file_evidence/)).toBeTruthy();
 });
 it('clears confirmation on changed input and rejects broad/oversize paths',()=>{
  const write=vi.fn(),client=api(vi.fn(),write);
  const v=render(<PRMaterialPreparation client={client} {...scope} {...pair} files={['src/a.ts']} enabled/>);
  fireEvent.click(screen.getByRole('checkbox'));
  v.rerender(<PRMaterialPreparation client={client} {...scope} {...pair} cardVersion={6} files={['src/a.ts']} enabled/>);
  expect((screen.getByRole('button',{name:'准备固定材料清单'}) as HTMLButtonElement).disabled).toBe(true);
  v.rerender(<PRMaterialPreparation client={client} {...scope} {...pair} files={['src/**']} enabled/>);
  expect((screen.getByRole('checkbox') as HTMLInputElement).disabled).toBe(true);
  v.rerender(<PRMaterialPreparation client={client} {...scope} {...pair} files={Array.from({length:17},(_,i)=>'src/'+i+'.ts')} enabled/>);
  expect((screen.getByRole('checkbox') as HTMLInputElement).disabled).toBe(true);expect(write).not.toHaveBeenCalled();
 });
 it('does not accept a receipt for another card or infer review approval',async()=>{
  const write=vi.fn().mockResolvedValue({...manifest,card_id:'wrong'});
  render(<PRMaterialPreparation client={api(vi.fn(),write)} {...scope} {...pair} files={['src/a.ts','tests/a.test.ts']} enabled/>);
  fireEvent.click(screen.getByRole('checkbox'));fireEvent.click(screen.getByRole('button',{name:'准备固定材料清单'}));
  expect(await screen.findByRole('alert')).toBeTruthy();
  expect(screen.queryByText(/材料清单完整（不代表/)).toBeNull();
 });
});
describe('Owner advisory principal ledger',()=>{
 it('only confirms current observation with exact scope and explicit consent',async()=>{
  const read=vi.fn().mockResolvedValue(ledger),write=vi.fn().mockResolvedValue(record);
  render(<PRPrincipalAssociation client={api(read,write)} {...scope} cardID={cardID} cardVersion={cardVersion} nodeID={nodeID} previousNodes={[]}/>);
  const button=await screen.findByRole('button',{name:'确认账号关联（仅提示）'}) as HTMLButtonElement;
  expect(button.disabled).toBe(true);
  fireEvent.change(screen.getByRole('textbox',{name:'确认或撤销原因'}),{target:{value:'Owner核对'}});
  fireEvent.click(screen.getByRole('checkbox'));fireEvent.click(button);
  await waitFor(()=>expect(write).toHaveBeenCalledTimes(1));
  expect(read.mock.calls[0][0]).toBe('/pr-inspection-principals/node_a?card_id=pr_card');
  expect(write.mock.calls[0][1]).toEqual({action:'confirm',expected_version:0,expected_project_id:projectID,expected_repository_id:42,expected_policy_version:2,expected_config_version:3,reason:'Owner核对',card_id:cardID,expected_receipt_id:'receipt_a',expected_account_id:11,lifetime_seconds:3600});
 });
 it('revoke remains available for unknown expired observation and omits grant details',async()=>{
  const read=vi.fn().mockResolvedValue({...ledger,current_observation:undefined,state:'unknown_current_observation',existing:record}),write=vi.fn().mockResolvedValue({...record,binding:{...binding,version:2,revoked:true}});
  render(<PRPrincipalAssociation client={api(read,write)} {...scope} cardID={cardID} cardVersion={cardVersion} nodeID={nodeID} previousNodes={[]}/>);
  const button=await screen.findByRole('button',{name:'撤销账号关联'});
  expect(screen.queryByRole('button',{name:'确认账号关联（仅提示）'})).toBeNull();
  fireEvent.change(screen.getByRole('textbox',{name:'确认或撤销原因'}),{target:{value:'撤销'}});
  fireEvent.click(screen.getByRole('checkbox'));fireEvent.click(button);
  await waitFor(()=>expect(write).toHaveBeenCalledTimes(1));
  expect(write.mock.calls[0][1]).toEqual({action:'revoke',expected_version:1,expected_project_id:projectID,expected_repository_id:42,expected_policy_version:2,expected_config_version:3,reason:'撤销'});
 });
 it('rejects a different node, project or apparent independent approval',async()=>{
  const read=vi.fn().mockResolvedValue({...ledger,independent_execution_verified:true}),write=vi.fn();
  render(<PRPrincipalAssociation client={api(read,write)} {...scope} cardID={cardID} cardVersion={cardVersion} nodeID={nodeID} previousNodes={[]}/>);
  expect(await screen.findByRole('alert')).toBeTruthy();
  expect(screen.queryByRole('button',{name:'确认账号关联（仅提示）'})).toBeNull();expect(write).not.toHaveBeenCalled();
 });
});
