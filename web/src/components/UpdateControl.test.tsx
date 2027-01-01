import {act, fireEvent, render, screen, waitFor} from '@testing-library/react';
import {it, expect, vi} from 'vitest';
import {ApiClient} from '../api/client';
import {UpdateControl} from './UpdateControl';

const offer = {id: 'a'.repeat(64),tag:'v0.2.6',commit:'b'.repeat(40)};
const build = {commit:'c'.repeat(40),tag:'v0.2.5',clean:true,platform:'windows-amd64'};
const ready = {phase:'download',checked_at:'2027-01-01T09:30:00Z',ready:true,blockers:[],notices:[]};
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
 const read=vi.spyOn(client,'read').mockResolvedValue({build,state:'available',offer,can_activate:true,readiness:ready,message:'发现已验证的新版本。'});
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
   const read=vi.spyOn(client,'read').mockResolvedValue({build,state:'available',offer,can_activate:true,readiness:ready,message:'发现已验证的新版本。'});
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

const blocked = {phase:'download',checked_at:'2027-01-01T09:30:00Z',ready:false,
 blockers:[{code:'run_unconfirmed',kind:'run',id:'run_'+'3'.repeat(32),task_id:'task_'+'4'.repeat(32),message:'原执行尚未确认停止',impact:'不能下载并自动重启',action:'等待原主机提交停止回执'}],
 notices:[{code:'candidate_preserved',kind:'candidate',message:'固定候选可保留',impact:'原检查记录不变',action:'无需取消任务'}]};
it('surfaces download blockers and preservation notices before any mutation, then read-only rechecks', async () => {
 const client=new ApiClient('');
 const read=vi.spyOn(client,'read').mockResolvedValue({build,state:'available',offer,can_activate:true,readiness:blocked,message:'发现已验证的新版本。'});
 const write=vi.spyOn(client,'write');
 render(<UpdateControl client={client}/>);
 fireEvent.click(await screen.findByText('发现更新'));
 expect(await screen.findByText(/下载前停机准备：尚不满足/)).toBeTruthy();
 expect(screen.getByText(/原执行尚未确认停止/)).toBeTruthy();
 expect(screen.getByText(/固定候选可保留/)).toBeTruthy();
 expect(screen.getByText(/等待原主机提交停止回执/)).toBeTruthy();
 const update=screen.getByRole('button',{name:'更新并重启'}) as HTMLButtonElement;
 expect(update.disabled).toBe(true);
 fireEvent.click(update); expect(write).not.toHaveBeenCalled();
 read.mockResolvedValue({build,state:'available',offer,can_activate:true,readiness:ready,message:'发现已验证的新版本。'});
 fireEvent.click(screen.getByRole('button',{name:'重新核对停机准备'}));
 await waitFor(()=>expect(update.disabled).toBe(false));
 expect(write).not.toHaveBeenCalled();
});
it('separates verified staged artifact and old running build, blocks activation when new remote intent is unresolved', async()=>{
 const client=new ApiClient('');
 const activation={...blocked,phase:'activation',blockers:[{code:'remote_unknown',kind:'intent',message:'远端写入结果未知',impact:'已暂存制品保留，不能安装',action:'只读核对原发布意图，勿重复推送'}]};
 vi.spyOn(client,'read').mockResolvedValue({build,state:'staged',offer,staged_offer:offer,can_activate:true,readiness:activation,message:'暂存成功，安装被阻止。'});
 const write=vi.spyOn(client,'write');
 render(<UpdateControl client={client}/>);
 fireEvent.click(await screen.findByText('软件更新'));
 expect(await screen.findByText(/当前运行：v0.2.5/)).toBeTruthy();
 expect(screen.getByText(/已校验暂存：v0.2.6/)).toBeTruthy();
 expect(screen.getByText(/安装前停机准备：尚不满足/)).toBeTruthy();
 expect(screen.getByText(/远端写入结果未知/)).toBeTruthy();
 const install=screen.getByRole('button',{name:'安装并重启'}) as HTMLButtonElement;
 expect(install.disabled).toBe(true);fireEvent.click(install);expect(write).not.toHaveBeenCalled();
 expect(screen.getByText('安装与重启尚未执行。')).toBeTruthy();
 expect(screen.queryByText('已启动目标版本。')).toBeNull();
});
it('keeps an older API explicit and links safe maintenance guidance without pretending readiness', async()=>{
 const client=new ApiClient('');
 vi.spyOn(client,'read').mockResolvedValue({build,state:'available',offer,can_activate:true,message:'旧版发现更新'});
 render(<UpdateControl client={client}/>);
 fireEvent.click(await screen.findByText('发现更新'));
 expect(screen.getByText(/尚未提供结构化停机预检/)).toBeTruthy();
 expect(screen.getByRole('link',{name:/旧版维护与更新说明/})).toBeTruthy();
 expect(screen.getByRole('button',{name:'旧版：下载并尝试重启'})).toBeTruthy();
 expect(screen.queryByText(/已核对，可继续/)).toBeNull();
});
it('re-reads readiness after a server-side race rejects the download and does not replay it', async()=>{
 const client=new ApiClient('');
 const read=vi.spyOn(client,'read').mockResolvedValue({build,state:'available',offer,can_activate:true,readiness:ready,message:'发现已验证的新版本。'});
 const write=vi.spyOn(client,'write').mockRejectedValue(new Error('stop evidence changed'));
 render(<UpdateControl client={client}/>);
 fireEvent.click(await screen.findByText('发现更新'));
 read.mockResolvedValue({build,state:'available',offer,can_activate:true,readiness:blocked,message:'发现已验证的新版本。'});
 fireEvent.click(screen.getByRole('button',{name:'更新并重启'}));
 await screen.findByText(/下载前停机准备：尚不满足/);
 expect((screen.getByRole('button',{name:'更新并重启'}) as HTMLButtonElement).disabled).toBe(true);
 expect(write).toHaveBeenCalledTimes(1);
});
it.each([{...ready,phase:'activation'},{...ready,blockers:blocked.blockers},null])('does not offer current-phase activation on malformed or stale readiness %o', async invalid=>{
 const client=new ApiClient('');
 vi.spyOn(client,'read').mockResolvedValue({build,state:'available',offer,can_activate:true,readiness:invalid,message:'发现已验证的新版本。'});
 render(<UpdateControl client={client}/>);
 fireEvent.click(await screen.findByText('发现更新'));
 expect(await screen.findByText(/无法核对当前阶段/)).toBeTruthy();
 expect((screen.getByRole('button',{name:'更新并重启'}) as HTMLButtonElement).disabled).toBe(true);
});

it('shows the actual known release-check schedule and correct record state/route without invented timing', async () => {
 const client = new ApiClient('');
 const issue = {...blocked.blockers[0],kind:'planning_run',state:'unknown_live'};
 vi.spyOn(client,'read').mockResolvedValue({build,state:'available',offer,can_activate:true,readiness:{...blocked,blockers:[issue]},message:'发现已验证的新版本。',checked_at:'2027-01-01T09:30:00Z',next_check_at:'2027-01-01T10:00:00Z',next_manual_check_at:'2099-01-01T00:00:00Z'});
 render(<UpdateControl client={client}/>);
 fireEvent.click(await screen.findByText('发现更新'));
 expect(screen.getByText(/最近检查发布渠道：/)).toBeTruthy();
 expect(screen.getByText(/下次自动检查：/)).toBeTruthy();
 expect(screen.getByText(/手动检查可再次请求：/)).toBeTruthy();
 expect(screen.getByText(/^Leader 规划：原执行尚未确认停止/)).toBeTruthy();
 expect(screen.getByText(/当前记录状态：执行存活未知/)).toBeTruthy();
 expect(screen.getByRole('link',{name:/查看原任务/}).getAttribute('href')).toBe('#tasks?id=task_'+'4'.repeat(32));
});
it('does not invent a release check schedule for older clients', async () => {
 const client=new ApiClient('');
 vi.spyOn(client,'read').mockResolvedValue({build,state:'available',offer,can_activate:true,message:'旧版发现更新'});
 render(<UpdateControl client={client}/>);
 fireEvent.click(await screen.findByText('发现更新'));
 expect(screen.queryByText(/下次自动检查/)).toBeNull();
 expect(screen.queryByText(/手动检查可再次请求/)).toBeNull();
 expect(screen.getByRole('link',{name:/安全更新、备份与回退说明/})).toBeTruthy();
});
it('prevents duplicate install after a confirmed restart reconnects to the old build even if a fresh offer is ready', async () => {
 vi.useFakeTimers();
 try {
   const client = new ApiClient('');
   const read = vi.spyOn(client,'read').mockResolvedValue({build,state:'available',offer,can_activate:true,readiness:ready,message:'可更新'});
   const write = vi.spyOn(client,'write').mockResolvedValue({build,state:'activating',offer,can_activate:true,restart_confirmed:true,message:'已确认重启交接'});
   await act(async()=>{render(<UpdateControl client={client}/>)});
   fireEvent.click(screen.getByText('发现更新'));
   read.mockRejectedValue(new Error('network disconnected'));
   await act(async()=>{fireEvent.click(screen.getByRole('button',{name:'更新并重启'}))});
   await act(async()=>{await vi.advanceTimersByTimeAsync(1600)});
   read.mockResolvedValue({build,state:'available',offer,can_activate:true,readiness:ready,message:'旧版仍在运行'});
   await act(async()=>{await vi.advanceTimersByTimeAsync(1600)});
   expect(screen.getByText(/上一轮重启结果尚待确认，暂停再次安装/)).toBeTruthy();
   const update=screen.getByRole('button',{name:'更新并重启'}) as HTMLButtonElement;
   expect(update.disabled).toBe(true);
   fireEvent.click(update); expect(write).toHaveBeenCalledTimes(1);
   expect(screen.getByRole('button',{name:'重新核对运行版本'})).toBeTruthy();
 } finally {vi.useRealTimers()}
});

it('ignores a stale poll arriving after a manual blocked readiness recheck', async()=>{
 vi.useFakeTimers();
 try {
   let finishPoll: (value: unknown) => void = () => {};
   const client = new ApiClient('');
   const available = {build,state:'available',offer,can_activate:true,readiness:ready,message:'可更新'};
   const read = vi.spyOn(client,'read').mockResolvedValue(available);
   await act(async()=>{render(<UpdateControl client={client}/>)});
   fireEvent.click(screen.getByText('发现更新'));
   read.mockImplementationOnce(()=>new Promise(resolve=>{finishPoll=resolve;}));
   await act(async()=>{await vi.advanceTimersByTimeAsync(60_100)});
   read.mockResolvedValue({...available,readiness:blocked});
   await act(async()=>{fireEvent.click(screen.getByRole('button',{name:'重新核对停机准备'}))});
   expect(screen.getByText(/下载前停机准备：尚不满足/)).toBeTruthy();
   await act(async()=>{finishPoll(available)});
   expect(screen.getByText(/下载前停机准备：尚不满足/)).toBeTruthy();
   expect((screen.getByRole('button',{name:'更新并重启'}) as HTMLButtonElement).disabled).toBe(true);
 } finally {vi.useRealTimers()}
});

it('does not treat a staged old-build response immediately after confirmed handoff as proof of rollback', async () => {
 const client = new ApiClient('');
 const available = {build,state:'available',offer,can_activate:true,readiness:ready,message:'有新版'};
 const read=vi.spyOn(client,'read').mockResolvedValue(available);
 const write=vi.spyOn(client,'write').mockResolvedValue({build,state:'activating',offer,can_activate:true,restart_confirmed:true,message:'已确认交接'});
 render(<UpdateControl client={client}/>);
 fireEvent.click(await screen.findByText('发现更新'));
 // The observer need not see a network gap. Only the confirmed target
 // build or actual supervisory recovery evidence could settle the outcome.
 read.mockResolvedValue({...available,state:'staged',staged_offer:offer,readiness:{...ready,phase:'activation'},message:'暂存仍在'});
 fireEvent.click(screen.getByRole('button',{name:'更新并重启'}));
 await screen.findByText(/上一轮重启结果尚待确认/);
 expect(await screen.findByText(/暂存制品仍在；上一轮安装结果未核实/)).toBeTruthy();
 expect(screen.queryByText('安装与重启尚未执行。')).toBeNull();
 const install=screen.getByRole('button',{name:'安装并重启'}) as HTMLButtonElement;
 expect(install.disabled).toBe(true);
 fireEvent.click(install); expect(write).toHaveBeenCalledTimes(1);
});

it('permits an explicit retry of a known unstarted activation only after renewed readiness', async () => {
 const client=new ApiClient('');
 const activation={...ready,phase:'activation'};
 const stopBlocked={...blocked,phase:'activation'};
 const staged={build,state:'staged',offer,staged_offer:offer,can_activate:true,readiness:stopBlocked,message:'预检阻断，尚未安装'};
 const read=vi.spyOn(client,'read').mockResolvedValue(staged);
 const write=vi.spyOn(client,'write').mockResolvedValue({...staged,state:'activating',readiness:activation,restart_confirmed:false,message:'正在准备安装'});
 render(<UpdateControl client={client}/>);
 fireEvent.click(await screen.findByText('软件更新'));
 const install=screen.getByRole('button',{name:'安装并重启'}) as HTMLButtonElement;
 expect(install.disabled).toBe(true);
 read.mockResolvedValue({...staged,readiness:activation,message:'当前预检通过，尚未安装'});
 fireEvent.click(screen.getByRole('button',{name:'重新核对停机准备'}));
 await waitFor(()=>expect(install.disabled).toBe(false));
 expect(write).not.toHaveBeenCalled();
 fireEvent.click(install);
 await waitFor(()=>expect(write).toHaveBeenCalledTimes(1));
 expect(write).toHaveBeenCalledWith('/local/update/install',{offer_id:offer.id},undefined,{'X-Coordica-Local':'1'},expect.any(Function));
});

it.each(['failure_code','blocker'] as const)('retains the unresolved server handoff fence from %s across status reads', async kind => {
 const client=new ApiClient('');
 const activation={...ready,phase:'activation'};
 const unknownIssue={code:'activation_handoff_unresolved',kind:'supervisor',message:'安装交接结果未知',impact:'保持原证据',action:'核对原监督器'};
 const staged={build,state:'staged',offer,staged_offer:offer,can_activate:true,readiness:kind==='blocker'?{...activation,ready:false,blockers:[unknownIssue]}:activation,
   ...(kind==='failure_code'?{failure_code:'activation_handoff_unresolved'}:{}),message:'保留暂存制品'};
 const read=vi.spyOn(client,'read').mockResolvedValue(staged);
 const write=vi.spyOn(client,'write');
 render(<UpdateControl client={client}/>);
 fireEvent.click(await screen.findByText('软件更新'));
 expect(screen.getByText(/安装交接或保全见证结果未决，不能重试安装/)).toBeTruthy();
 expect(screen.queryByText('安装与重启尚未执行。')).toBeNull();
 expect(screen.queryByText(/安装前停机准备：已核对，可继续/)).toBeNull();
 const install=screen.getByRole('button',{name:'安装并重启'}) as HTMLButtonElement;
 const check=screen.getByRole('button',{name:'检查更新'}) as HTMLButtonElement;
 expect(install.disabled).toBe(true); expect(check.disabled).toBe(true);
 fireEvent.click(install); fireEvent.click(check); expect(write).not.toHaveBeenCalled();
 const prev=read.mock.calls.length;
 fireEvent.click(screen.getByRole('button',{name:'重新核对运行版本'}));
 await waitFor(()=>expect(read.mock.calls.length).toBeGreaterThan(prev));
 expect(install.disabled).toBe(true); expect(write).not.toHaveBeenCalled();
});
