import {render,screen,waitFor} from '@testing-library/react';
import {describe,it,expect,vi} from 'vitest';
import type {ApiClient} from '../api/client';
import {PRViewerAdvisory} from './PRViewerAdvisory';

const cardID='card_fixture',head='a'.repeat(40),base='b'.repeat(40);
const rec=(node:string,current:boolean,card=cardID)=>({card_id:card,node_id:node,source:'runner_advisory',received_at:'2027-01-01T00:00:00Z',viewer_current:current,viewer_author_relation:'same_account',receipt:{grant:{card_id:card,node_id:node,head,base},observation:{viewer_account_id:11}}});
const client=(read:ReturnType<typeof vi.fn>)=>({read} as unknown as ApiClient);
describe('PR viewer advisory only',()=>{
 it('labels same account across historical nodes and current author without claiming independence',async()=>{
  const read=vi.fn().mockResolvedValue({records:[rec('node_a',true),rec('node_b',false)]});
  render(<PRViewerAdvisory client={client(read)} cardID={cardID} version={1} head={head} base={base}/>);
  expect(await screen.findByText(/当前主责节点 node_a.*同一账号/)).toBeTruthy();
  expect(screen.getByText(/本页历史观察中 2 台节点/)).toBeTruthy();
  expect(screen.queryByText(/当前主责节点 node_b/)).toBeNull();
  expect(read.mock.calls[0][0]).toBe('/pr-inspection/card_fixture/node-observations');
 });
 it('does not show mismatched or rejected records and clears old current observation when scope changes',async()=>{
  const read=vi.fn().mockResolvedValueOnce({records:[rec('node_a',true)]}).mockResolvedValueOnce({records:[rec('wrong',true,'foreign')]});
  const c=client(read);
  const v=render(<PRViewerAdvisory client={c} cardID={cardID} version={1} head={head} base={base}/>);
  await screen.findByText(/当前主责节点 node_a/);
  v.rerender(<PRViewerAdvisory client={c} cardID={cardID} version={2} head={'c'.repeat(40)} base={base}/>);
  await waitFor(()=>expect(read).toHaveBeenCalledTimes(2));
  expect(await screen.findByText(/账号观察暂不可用/)).toBeTruthy();
  expect(screen.queryByText(/当前主责节点/)).toBeNull();
 });
});
