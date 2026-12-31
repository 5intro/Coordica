import {fireEvent, render, screen, waitFor} from '@testing-library/react';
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
 const write=vi.spyOn(client,'write').mockResolvedValue({build,state:'activating',offer,can_activate:true,message:'正在准备重启。'});
 render(<UpdateControl client={client}/>);
 fireEvent.click(await screen.findByText('发现更新'));
 read.mockResolvedValue({build:{...build,commit:offer.commit},state:'current',can_activate:true,message:'当前版本。'});
 fireEvent.click(screen.getByRole('button',{name:'更新并重启'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith('/local/update/stage',{offer_id:offer.id},undefined,{'X-Coordica-Local':'1'},expect.any(Function)));
 await screen.findByText('已启动目标版本。');
});
