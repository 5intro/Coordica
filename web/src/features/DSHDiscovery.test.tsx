import { fireEvent,render,screen,waitFor } from '@testing-library/react';
import { expect,it,vi,describe,beforeEach,afterEach } from 'vitest';
import { ApiClient } from '../api/client';
import { LocalClient, type LocalDSHCLI } from '../api/localClient';
import { centerSnapshot } from '../test/connectionInfo';
import { nodeSnapshot } from '../test/nodeSnapshot';
import { Agents } from './Agents';
import { DSHDiscovery } from './DSHDiscovery';
import { RunnerWorkspace } from './RunnerWorkspace';
import { LocalDSHConfig } from './LocalDSHConfig';

// Shared workspace routing intentionally persists in the URL. Isolate each
// independent browser fixture without resetting production navigation.
beforeEach(()=>window.history.replaceState({}, '', '#overview'));
afterEach(()=>window.history.replaceState({}, '', '#overview'));

const refresh=()=>undefined;
const raw='C:\\Users\\private\\dsh.exe private-env=secret';
const node={...nodeSnapshot.node,last_seen:new Date().toISOString(),scheduling_configured:true,tools:[{tool:'dsh',enabled:false,implement:false,review:false}]};
const cap={...node.capabilities![0],detail:raw,executable_source:'desktop',discovery_code:'startup_environment_stale'};
const fixture: LocalDSHCLI ={override:'C:\\My Tools\\dsh.exe',resolved_path:'',source:'explicit',code:'explicit_unavailable',status:'unavailable',can_configure:true};
describe('DSH CLI discovery evidence',()=>{
 it('shows safe source and reason without leaking raw detail, independent of disabled scheduling',()=>{
  window.location.hash='#agents';
  const snapshot={...centerSnapshot,nodes:[{...node,capabilities:[cap]}]};
  render(<Agents snapshot={snapshot} client={new ApiClient('fixture')} refresh={refresh} navigate={vi.fn()}/>);
  expect(screen.getByText(/Runner 启动环境 PATH 可能较旧/)).toBeTruthy();
  expect(screen.getByText(/已安装 DSH 桌面应用入口/)).toBeTruthy();
  expect(screen.getByText(/调度权限禁用或未授权/)).toBeTruthy();
  expect(screen.queryByText(raw)).toBeNull();
  expect(screen.queryByRole('button',{name:'本机 DSH CLI 设置'})).toBeNull();
  window.location.hash='';
 });
 it.each([
  ['entry_not_found','未找到 DSH CLI 入口'],['explicit_unavailable','手动指定的 CLI 已失效'],['path_unsupported','CLI 路径或入口类型不支持'],
  ['version_failed','版本探测失败'],['acp_handshake_failed','ACP 握手失败'],['acp_catalog_failed','ACP 会话或模型目录探测失败'],
 ])('distinguishes discovery code %s',(code,label)=>{
  render(<DSHDiscovery node={node} capability={{...cap,discovery_code:code}} stale={false}/>);
  expect(screen.getByText(new RegExp(label))).toBeTruthy();
 });
 it('uses local-only API and keeps existing override when unavailable',async()=>{
  const client=new LocalClient();
  vi.spyOn(client,'dshCli').mockResolvedValue(fixture);
  const save=vi.spyOn(client,'configureDSHCLI').mockResolvedValue({...fixture,status:'pending'});
  render(<LocalDSHConfig client={client} refresh={refresh}/>);
  fireEvent.click(screen.getByRole('button',{name:'本机 DSH CLI 设置'}));
  await screen.findByText(/手动指定的 CLI 已失效/);
  const input=screen.getByLabelText(/手动 CLI 绝对路径/) as HTMLInputElement;
  expect(input.value).toBe(fixture.override);
  fireEvent.click(screen.getByRole('button',{name:'按当前配置重新探测'}));
  await waitFor(()=>expect(save).toHaveBeenCalledWith(fixture.override));
  expect(await screen.findByText(/本机重测等待回执/)).toBeTruthy();
  expect(input.value).toBe(fixture.override);
 });
 it('exposes explicit local clear and idle fence; no automatic write',async()=>{
  const client=new LocalClient();
  const get=vi.spyOn(client,'dshCli').mockResolvedValueOnce({...fixture,can_configure:false}).mockResolvedValue(fixture);
  const save=vi.spyOn(client,'configureDSHCLI').mockResolvedValue({...fixture,override:'',status:'pending'});
  render(<LocalDSHConfig client={client} refresh={refresh}/>);
  fireEvent.click(screen.getByRole('button',{name:'本机 DSH CLI 设置'}));
  await screen.findByText(/本机忙碌或尚未确认停止/);
  const clear=screen.getByRole('button',{name:'明确清除手动入口并重测'}) as HTMLButtonElement;
  expect(clear.disabled).toBe(true);
  expect(save).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button',{name:'刷新本机配置与探测结果'}));
  await waitFor(()=>expect(clear.disabled).toBe(false));
  expect(get).toHaveBeenCalledTimes(2);
  fireEvent.click(clear);
  await waitFor(()=>expect(save).toHaveBeenCalledExactlyOnceWith(''));
 });
 it('has the local config action on Windows Runner Agent page only',async()=>{
  const client=new LocalClient();
  vi.spyOn(client,'snapshot').mockResolvedValue({...nodeSnapshot,node:{...node,capabilities:[cap]}});
  const get=vi.spyOn(client,'dshCli').mockResolvedValue(fixture);
  render(<RunnerWorkspace client={client}/>);
  await screen.findByText('规范化问候姓名');
  expect(screen.queryByRole('button',{name:'本机 DSH CLI 设置'})).toBeNull();
  fireEvent.click(screen.getByRole('button',{name:'Agent 管理'}));
  fireEvent.click(screen.getByRole('button',{name:'本机 DSH CLI 设置'}));
  await waitFor(()=>expect(get).toHaveBeenCalledTimes(1));
  expect(await screen.findByText(/本机已保存手动入口/)).toBeTruthy();
 });
});

it('polls only readback after explicit probe request, with no repeated mutation',async()=>{
 const client=new LocalClient();
 const get=vi.spyOn(client,'dshCli').mockResolvedValueOnce(fixture).mockResolvedValue({...fixture,code:'ready',status:'ready',resolved_path:fixture.override});
 const save=vi.spyOn(client,'configureDSHCLI').mockResolvedValue({...fixture,status:'pending'});
 render(<LocalDSHConfig client={client} refresh={refresh}/>);
 fireEvent.click(screen.getByRole('button',{name:'本机 DSH CLI 设置'}));
 await screen.findByText(/手动指定的 CLI 已失效/);
 fireEvent.click(screen.getByRole('button',{name:'按当前配置重新探测'}));
 await screen.findByText(/CLI 版本与 ACP 探测通过/,{},{timeout:4000});
 expect(get).toHaveBeenCalledTimes(2);
 expect(save).toHaveBeenCalledExactlyOnceWith(fixture.override);
});

it('does not present aged Runner discovery as current capability',async()=>{
 const client=new LocalClient();
 const readyCapability={...cap,available:true,discovery_code:'ready'};
 const read=vi.spyOn(client,'snapshot').mockResolvedValue({...nodeSnapshot,node:{...node,last_seen:new Date(Date.now()-60000).toISOString(),capabilities:[readyCapability]}});
 render(<RunnerWorkspace client={client}/>);
 await screen.findByText('规范化问候姓名');
 fireEvent.click(screen.getByRole('button',{name:'Agent 管理'}));
 expect(screen.getByText('上次报告 · 待核对')).toBeTruthy();
 expect(screen.getByText(/当前节点未核实。上次发现/)).toBeTruthy();
 expect(screen.queryByText(/最近发现状态/)).toBeNull();
 expect(screen.queryByText('探测可用')).toBeNull();
 // A fresh report, rather than route navigation or merely a cached ready
 // field, must be what restores the current discovery badge.
 read.mockResolvedValue({...nodeSnapshot,node:{...node,last_seen:new Date().toISOString(),capabilities:[readyCapability]}});
 fireEvent.click(screen.getByRole('button',{name:'刷新 ↻'}));
 expect(await screen.findByText('探测可用')).toBeTruthy();
 expect(screen.getByText(/最近发现状态/)).toBeTruthy();
 expect(screen.queryByText('上次报告 · 待核对')).toBeNull();
});
