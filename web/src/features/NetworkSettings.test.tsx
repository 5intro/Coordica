import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe,it,expect,vi } from 'vitest';
import { ApiClient } from '../api/client';
import { NetworkSettings, RepositoryNetworkStatus } from './NetworkSettings';

const profile=(component:string)=>({component,saved:{mode:'inherit'},active_mode:'inherit',source:'ambient',configured:false,valid:true});
const status={revision:'old',restart_required:false,profiles:['UPDATE','GIT','MODEL','SANDBOX'].map(profile)};
describe('component network settings',()=>{
 it('saves independent updater settings and requests restart without changing current status',async()=>{
  const client=new ApiClient('owner');
  vi.spyOn(client,'read').mockResolvedValue(status);
  const write=vi.spyOn(client,'write').mockResolvedValue({...status,revision:'new',restart_required:true});
  render(<NetworkSettings client={client}/>);
  fireEvent.click(screen.getByRole('button',{name:'读取网络配置'}));
  const selector=await screen.findByLabelText('软件更新器模式');
  fireEvent.change(selector,{target:{value:'custom'}});
  fireEvent.change(screen.getByLabelText('软件更新器代理地址'),{target:{value:'http://127.0.0.1:7890'}});
  fireEvent.click(screen.getByRole('button',{name:'保存网络配置'}));
  await waitFor(()=>expect(write).toHaveBeenCalledWith('/local/network',{expected_revision:'old',settings:{profiles:{UPDATE:{mode:'custom',origin:'http://127.0.0.1:7890',no_proxy:''},GIT:{mode:'inherit'},MODEL:{mode:'inherit'},SANDBOX:{mode:'inherit'}}}},undefined,{'X-Coordica-Local':'1'}));
  expect(await screen.findByText(/等本机任务空闲后手动重启/)).toBeTruthy();
 });
 it('displays safe phase and offers a manual retry only to Owner',async()=>{
  const client=new ApiClient('owner'), refresh=vi.fn();
  const write=vi.spyOn(client,'write').mockResolvedValue(null);
  const issue={stage:'candidate_prepare',code:'git_auth',message:'Git 非交互认证失败',last_attempt:'2027-01-01T00:00:00Z',retry_at:'2027-01-01T00:00:30Z',failures:2};
  const {rerender}=render(<RepositoryNetworkStatus issue={issue} client={client} refresh={refresh}/>);
  expect(screen.getByText(/固定候选准备/)).toBeTruthy();
  fireEvent.click(screen.getByRole('button',{name:'重新检测 Git 仓库'}));
  await waitFor(()=>expect(refresh).toHaveBeenCalled());
  expect(write).toHaveBeenCalledWith('/repository-network/retry',{});
  rerender(<RepositoryNetworkStatus issue={issue}/>);
  expect(screen.queryByRole('button',{name:'重新检测 Git 仓库'})).toBeNull();
 });
});
