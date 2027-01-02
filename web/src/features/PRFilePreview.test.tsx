import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ApiClient } from '../api/client';
import { PRFilePreview } from './PRFilePreview';

it('loads only explicit current file, rejects stale late result and hides unavailable diff',async()=>{
 const client=new ApiClient('token');
 const head='a'.repeat(40),base='b'.repeat(40);
 let complete:(value:unknown)=>void=()=>undefined;
 const read=vi.spyOn(client,'read').mockImplementation(()=>new Promise(resolve=>{complete=resolve}));
 const props={client,cardID:'pr_test',version:2,head,base,files:['src/a.ts'],enabled:true};
 const view=render(<PRFilePreview {...props}/>);
 expect(read).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole('button',{name:'src/a.ts'}));
 expect(read).toHaveBeenCalledWith('/pr-inspection/pr_test/file?path=src%2Fa.ts&head='+head+'&base='+base+'&version=2',expect.any(AbortSignal));
 view.rerender(<PRFilePreview {...props} version={3} head={'c'.repeat(40)}/>);
 complete({head,base,path:'src/a.ts',diff_state:'complete',diff:'stale secret'});
 expect(screen.queryByText('stale secret')).toBeNull();
 fireEvent.click(screen.getByRole('button',{name:'src/a.ts'}));
 complete({head:'c'.repeat(40),base,path:'src/a.ts',status:'modified',additions:1,deletions:1,changes:2,diff_state:'patch_incomplete',diff:'partial payload',source_state:'removed_from_head'});
 await waitFor(()=>expect(screen.getByText('文本差异计数、完整性或上限未通过，不展示截断内容')).toBeTruthy());
 expect(screen.queryByText('partial payload')).toBeNull();
});
