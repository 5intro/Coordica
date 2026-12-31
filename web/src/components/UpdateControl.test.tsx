import {act, fireEvent, render, screen, waitFor} from '@testing-library/react';
import {it, expect, vi} from 'vitest';
import {ApiClient} from '../api/client';
import {UpdateControl} from './UpdateControl';

const offer = {id: 'a'.repeat(64),tag:'v0.2.6',commit:'b'.repeat(40)};
const build = {commit:'c'.repeat(40),clean:true,platform:'linux-amd64'};
it('offers verified download but never claims the binary is installed',async()=>{
 const client=new ApiClient('');const read=vi.spyOn(client,'read').mockResolvedValue({build,state:'available',offer,message:'发现已验证的新版本。'});
 const write=vi.spyOn(client,'write').mockResolvedValue({build,state:'staged',offer,message:'新版制品已核验并暂存；尚未替换或重启程序。'});
 render(<UpdateControl client={client}/>);
 await screen.findByText('发现更新');expect(write).not.toHaveBeenCalled();
 read.mockResolvedValue({build,state:'staged',offer,message:'新版制品已核验并暂存；尚未替换或重启程序。'});
 fireEvent.click(screen.getByText('发现更新'));
 fireEvent.click(screen.getByRole('button',{name:'下载并校验'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith('/local/update/stage',{offer_id:offer.id},undefined,{'X-Coordica-Local':'1'},expect.any(Function)));
 await screen.findByText('安装与重启尚未执行。');
 expect(screen.queryByText('已安装新版')).toBeNull();
});

it('allows managed update and only reports success after observing the target build',async()=>{
 const client=new ApiClient('');
 const read=vi.spyOn(client,'read').mockResolvedValue({build,state:'available',offer,can_activate:true,message:'发现已验证的新版本。'});
 const write=vi.spyOn(client,'write').mockResolvedValue({build,state:'activating',offer,can_activate:true,restart_confirmed:true,message:'正在准备重启。'});
 render(<UpdateControl client={client}/>);
 fireEvent.click(await screen.findByText('发现更新'));
 read.mockResolvedValue({build:{...build,commit:offer.commit},state:'current',can_activate:true,message:'当前版本。'});
 fireEvent.click(screen.getByRole('button',{name:'更新并重启'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith('/local/update/stage',{offer_id:offer.id},undefined,{'X-Coordica-Local':'1'},expect.any(Function)));
 await screen.findByText('已启动目标版本。');
});

it('allows a read-only check after ordinary mode staged an earlier release', async () => {
 const client=new ApiClient('');
 const staged={build,state:'staged',offer,staged_offer:offer,message:'暂存完成'};
 const read=vi.spyOn(client,'read').mockResolvedValue(staged);
 const next={id:'d'.repeat(64),tag:'v0.2.7',commit:'e'.repeat(40)};
 const write=vi.spyOn(client,'write').mockResolvedValue({build,state:'available',offer:next,staged_offer:offer,message:'新版本可用'});
 render(<UpdateControl client={client}/>);
 fireEvent.click(await screen.findByText('软件更新'));
 const button=await screen.findByRole('button',{name:'检查更新'});
 await waitFor(()=>expect((button as HTMLButtonElement).disabled).toBe(false));
 read.mockResolvedValue({build,state:'available',offer:next,staged_offer:offer,message:'新版本可用'});
 fireEvent.click(button);
 await waitFor(()=>expect(write).toHaveBeenCalledWith('/local/update/check',{},undefined,{'X-Coordica-Local':'1'},expect.any(Function)));
 await screen.findByText(/保留已暂存/);
 expect(write.mock.calls.some(call=>call[0].endsWith('stage'))).toBe(false);
});


it.each(['target','old','timeout'] as const)('distinguishes a confirmed restart from an unverified %s outcome', async outcome => {
 vi.useFakeTimers();
 try {
   const client=new ApiClient('');
   const observations=vi.fn();
   const read=vi.spyOn(client,'read').mockResolvedValue({build,state:'available',offer,can_activate:true,message:'发现已验证的新版本。'});
   const write=vi.spyOn(client,'write').mockResolvedValue({build,state:'activating',offer,can_activate:true,restart_confirmed:true,message:'已确认重启交接'});
   await act(async()=>{render(<UpdateControl client={client} onObservation={observations}/>)});
   fireEvent.click(screen.getByText('发现更新'));
   read.mockRejectedValue(new Error('ordinary network error'));
   await act(async()=>{fireEvent.click(screen.getByRole('button',{name:'更新并重启'}))});
   await act(async()=>{await vi.advanceTimersByTimeAsync(1600)});
   expect(screen.getByText(/程序正在重启，正在自动重连/)).toBeTruthy();
   expect(observations.mock.calls.some(([v])=>v.restart==='pending')).toBe(true);
   if(outcome==='timeout'){
     await act(async()=>{await vi.advanceTimersByTimeAsync(181000)});
     expect(screen.getByText(/重启等待超时/)).toBeTruthy();
   } else {
     read.mockResolvedValue({build:outcome==='target'?{...build,commit:offer.commit}:build,state:'current',can_activate:true,message:'当前版本'});
     await act(async()=>{await vi.advanceTimersByTimeAsync(1600)});
     expect(screen.getByText(outcome==='target'?'已启动目标版本。':/重新连接后仍未看到目标版本/)).toBeTruthy();
   }
   expect(write).toHaveBeenCalledTimes(1);
 } finally {vi.useRealTimers()}
});

it('does not describe an ordinary network interruption as an expected update restart', async () => {
 const client=new ApiClient('');
 vi.spyOn(client,'read').mockRejectedValue(new Error('ordinary network error'));
 const observations=vi.fn();
 render(<UpdateControl client={client} onObservation={observations}/>);
 fireEvent.click(await screen.findByText('软件更新'));
 await screen.findByText('ordinary network error');
 expect(screen.queryByText(/正在自动重连/)).toBeNull();
 expect(observations).not.toHaveBeenCalled();
});
