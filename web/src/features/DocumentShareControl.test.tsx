import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ApiClient } from '../api/client';
import { nodeSnapshot } from '../test/nodeSnapshot';
import { DocumentShareControl } from './DocumentShareControl';

it('pins explicit document version and selected node for grant and revoke', async () => {
  const client = new ApiClient('');
  const node = nodeSnapshot.node;
  const other = {...node,id:'node_other'};
  const doc = {id:'doc',project_id:'project',digest:'a'.repeat(64),decision:{action:'accept',document_version:2,actor_id:'owner',decided_at:''}};
  const share = {id:'share',project_id:'project',document_id:'doc',document_version:2,digest:doc.digest,node_id:node.id,version:1,revoked:false};
  const writes = vi.spyOn(client,'write').mockResolvedValueOnce(share).mockResolvedValueOnce({...share,version:2,revoked:true});
  const refresh = vi.fn();
  const rendered = render(<DocumentShareControl client={client} proposal={doc} shares={[]} stale={false} nodes={[node,other]} refresh={refresh}/>);
  expect((screen.getByRole('button',{name:'共享此版本'}) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.change(screen.getByLabelText('目标节点'),{target:{value:node.id}});
  fireEvent.click(screen.getByRole('button',{name:'共享此版本'}));
  await waitFor(()=>expect(refresh).toHaveBeenCalledTimes(1));
  expect(writes.mock.calls[0][1]).toEqual({project_id:'project',document_id:'doc',document_version:2,digest:doc.digest,node_id:node.id,expected_version:0,action:'grant'});
  rendered.rerender(<DocumentShareControl client={client} proposal={doc} shares={[share]} stale={false} nodes={[node,other]} refresh={refresh}/>);
  fireEvent.click(screen.getByRole('button',{name:'撤销共享'}));
  await waitFor(()=>expect(refresh).toHaveBeenCalledTimes(2));
  expect(writes.mock.calls[1][1]).toMatchObject({node_id:node.id,expected_version:1,action:'revoke'});
});
