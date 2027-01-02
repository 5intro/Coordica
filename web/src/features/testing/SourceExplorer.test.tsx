import { act, fireEvent,render,screen,waitFor } from '@testing-library/react';
import { afterEach, beforeEach, expect,it,vi } from 'vitest';
import { ApiClient } from '../../api/client';
import { centerSnapshot } from '../../test/connectionInfo';
import type { TestSourceIndex, TestSourceFile } from '../../api.generated';
import { SourceExplorer } from './SourceExplorer';

const sha='a'.repeat(40), other='b'.repeat(40);
const index:TestSourceIndex={commit:sha,entries:[{id:'case1',name:'TestWidget',path:'src/widget_test.go',language:'go',kind:'go_test',line:2,end_line:4,external_id:'example/src#TestWidget',state:'unrun'}],omitted_files:0,truncated:false};
const source:TestSourceFile={commit:sha,path:'src/widget_test.go',language:'go',digest:'c'.repeat(64),redacted:false,text:'package src\nfunc TestWidget(t *testing.T) {\n t.Fatal("old fixed source")\n}'};
beforeEach(()=>window.history.replaceState({},'','/#testing?sourceCommit='+sha));
afterEach(()=>window.history.replaceState({},'','/#'));
it('shows immutable source and distinguishes unrun from tested',async()=>{
 const client=new ApiClient('owner');
 const read=vi.spyOn(client,'read').mockImplementation(async path=>path.includes('source-index')?index:source);
 render(<SourceExplorer snapshot={centerSnapshot} client={client} refresh={vi.fn()}/>);
 await screen.findByText('TestWidget',{selector:'h3'});
 const code=await screen.findByRole('article',{name:'固定版本测试源码'});
 await waitFor(()=>expect(code.textContent).toContain('old fixed source'));
 expect(read.mock.calls.some(([path])=>path.includes('source-file')&&path.includes(sha)&&path.includes('src%2Fwidget_test.go'))).toBe(true);
 expect(screen.getAllByText('未有用例回执').length).toBeGreaterThan(0);
 expect(screen.getByRole('link',{name:'新增关联测试条目 →'}).getAttribute('href')).toContain('sourcePath=src%2Fwidget_test.go');
});
it('rejects mismatched source response and never flashes an old selection',async()=>{
 const client=new ApiClient('owner');
 let settle!:(value:unknown)=>void;
 vi.spyOn(client,'read').mockImplementation(async p=>{
   if(p.includes('source-index'))return p.includes(other)?{...index,commit:other}:index;
   if(p.includes(sha))return new Promise(resolve=>{settle=resolve});
   return {...source,commit:sha};
 });
 render(<SourceExplorer snapshot={centerSnapshot} client={client} refresh={vi.fn()}/>);
 await waitFor(()=>expect(settle).toBeDefined());
 fireEvent.change(screen.getByLabelText('完整提交 SHA'),{target:{value:other}});
 fireEvent.click(screen.getByRole('button',{name:'查看版本'}));
 await screen.findByText('源码标识或内容与所选版本不符。');
 await act(async()=>settle(source));
 expect(screen.queryByText(/old fixed source/)).toBeNull();
});
it('retains honest missing-source fallback for older Center',async()=>{
 const client=new ApiClient('owner');
 vi.spyOn(client,'read').mockRejectedValue(new Error('not found'));
 render(<SourceExplorer snapshot={centerSnapshot} client={client} refresh={vi.fn()}/>);
 expect(await screen.findByText('not found')).toBeTruthy();
 expect(screen.queryByText('TestWidget')).toBeNull();
});
