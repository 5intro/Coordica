import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { ApiClient } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { localRun, localTask, nodeSnapshot } from '../test/nodeSnapshot';
import { Agents } from './Agents';
import { RunnerTools } from './RunnerTools';
import { Runs } from './Runs';
import { nodePresence } from './management';

const node = nodeSnapshot.node;
const cap = node.capabilities![0];
const now = Date.parse('2027-01-01T00:00:00Z');
const date = (age: number) => new Date(now-age).toISOString();
const client = new ApiClient('owner');
const props = { client, refresh: vi.fn(), navigate: vi.fn() };
const directory = () => within(screen.getByRole('region', {name:'主机与 Agent'}));

beforeEach(() => {window.history.replaceState(null,'','/');});
afterEach(() => {vi.useRealTimers();vi.restoreAllMocks();window.history.replaceState(null,'','/');});

it('shows green fresh receipt, red expired receipt, and unknown for stale Center or missing timestamp', () => {
  vi.useFakeTimers();vi.setSystemTime(now+120000);
  const nodes = [{...node,name:'新鲜节点',last_seen:date(28000)}, {...node,id:'expired',name:'断联节点',last_seen:date(31000)},
    {...node,id:'missing',name:'尚无上报',last_seen:'0001-01-01T00:00:00Z'}, {...node,id:'future',name:'时钟异常',last_seen:date(-60000)}];
  const snapshot={...centerSnapshot,server_time:date(0),nodes};
  const view=render(<Agents {...props} snapshot={snapshot}/>);
  expect(directory().getByText('在线').classList.contains('online')).toBe(true);
  expect(directory().getByText('断联').classList.contains('offline')).toBe(true);
  expect(directory().getAllByText('状态待核对')).toHaveLength(2);
  fireEvent.change(screen.getByLabelText('主机连接状态'),{target:{value:'offline'}});
  expect(directory().getByText('断联节点')).toBeTruthy();expect(directory().queryByText('新鲜节点')).toBeNull();
  fireEvent.change(screen.getByLabelText('主机连接状态'),{target:{value:'active'}});
  act(()=>vi.advanceTimersByTime(3000));
  expect(directory().getAllByText('断联')).toHaveLength(2);
  view.rerender(<Agents {...props} snapshot={{...snapshot,server_time:date(-3000),nodes:nodes.map(n=>n.id===node.id?{...n,last_seen:date(-3000)}:n)}}/>);
  expect(directory().getByText('在线')).toBeTruthy();
  // Browser clock changes do not affect the Center receipt clock.
  vi.setSystemTime(now-120000);
  act(()=>vi.advanceTimersByTime(3000));
  expect(directory().getByText('在线')).toBeTruthy();
  act(()=>vi.advanceTimersByTime(18000));
  expect(directory().getAllByText('状态待核对')).toHaveLength(4);
  view.rerender(<Agents {...props} snapshot={snapshot} snapshotStale/>);
  expect(directory().getAllByText('状态待核对')).toHaveLength(4);
  expect(directory().queryByText('在线')).toBeNull();
  view.rerender(<Agents {...props} snapshot={{...snapshot,server_time:undefined}}/>);
  expect(directory().getAllByText('状态待核对')).toHaveLength(4);
  // Opening the Agent page later must not restart the snapshot age.
  view.rerender(<Agents {...props} snapshot={{...snapshot,server_time:date(0)}} snapshotReceivedAt={performance.now()-16000}/>);
  expect(directory().getAllByText('状态待核对')).toHaveLength(4);
  expect(nodePresence({...node,revoked:true},true,now)).toBe('revoked');
  expect(nodePresence({...node,last_seen:date(30000)},false,now)).toBe('online');
  expect(nodePresence({...node,last_seen:date(30001)},false,now)).toBe('offline');
});

it('removes only after server acknowledgement, never resurrects from an older poll, and keeps revoked history and unresolved Run',async()=>{
  const current={...node,name:'待删除主机',last_seen:new Date().toISOString()};
  const state={...centerSnapshot,nodes:[current],tasks:[localTask],runs:[{...localRun,state:'lost'}]};
  const write=vi.spyOn(client,'write').mockRejectedValueOnce(new Error('中心拒绝删除')).mockResolvedValueOnce({...current,revoked:true,version:2});
  vi.spyOn(window,'confirm').mockReturnValue(true);
  const view=render(<Agents {...props} snapshot={state}/>);
  fireEvent.click(screen.getByText('主机设置'));
  fireEvent.click(screen.getByRole('button',{name:'删除节点'}));
  expect((await screen.findByRole('alert')).textContent).toContain('中心拒绝删除');
  expect(directory().getByText('待删除主机')).toBeTruthy();
  fireEvent.click(screen.getByRole('button',{name:'删除节点'}));
  await waitFor(()=>expect(directory().queryByText('待删除主机')).toBeNull());
  expect(write).toHaveBeenCalledTimes(2);
  expect(write).toHaveBeenLastCalledWith('/nodes/node_local/revoke',{});
  expect(screen.getByRole('button',{name:/已删除节点 · 原执行待核对.*失联/})).toBeTruthy();
  // A stale response cannot put the node back on the normal page.
  view.rerender(<Agents {...props} snapshot={{...state,nodes:[{...current}]}}/>);
  expect(directory().queryByText('待删除主机')).toBeNull();
  const revoked={...state,nodes:[{...current,revoked:true,version:2}]};
  view.rerender(<Agents {...props} snapshot={revoked}/>);
  fireEvent.click(screen.getByRole('button',{name:'已删除节点（1）'}));
  expect(directory().getByText('待删除主机')).toBeTruthy();
  expect(directory().getByText('已删除')).toBeTruthy();
  expect(screen.queryByRole('button',{name:'删除节点'})).toBeNull();
  fireEvent.click(screen.getByRole('button',{name:'返回主机列表'}));
  expect(directory().queryByText('待删除主机')).toBeNull();
  view.unmount();render(<Agents {...props} snapshot={revoked}/>);
  expect(directory().queryByText('待删除主机')).toBeNull();
});

it('lists only detected Harness in Center but retains every local probe in Runner',()=>{
  const observed={...node,capabilities:[{...cap,tool:'codex',installed:true,available:true},{...cap,tool:'dsh',installed:true,available:false},{...cap,tool:'claude',installed:false,available:false}],tools:[{tool:'pending',enabled:false,implement:false,review:false}]};
  const view=render(<Agents {...props} snapshot={{...centerSnapshot,nodes:[observed]}}/>);
  expect(directory().getByText('codex')).toBeTruthy();expect(directory().getByText('dsh')).toBeTruthy();
  expect(directory().queryByText('claude')).toBeNull();expect(directory().queryByText('pending')).toBeNull();
  view.unmount();
  const runView=render(<Runs {...props} snapshot={{...centerSnapshot,nodes:[observed,{...observed,id:'retired',name:'已删除空闲主机',revoked:true}]}}/>);
  expect(screen.queryByText('claude')).toBeNull();expect(screen.queryByText('已删除空闲主机')).toBeNull();
  expect(screen.getByText('codex')).toBeTruthy();
  runView.unmount();
  render(<RunnerTools node={observed} stale={false}/>);
  for(const tool of ['codex','dsh','claude','pending'])expect(screen.getByText(tool)).toBeTruthy();
});


it('keeps host settings and removal controls distinct across tool changes and node selection',()=>{
  const error=vi.spyOn(console,'error').mockImplementation(()=>{});
  const first={...node,name:'原主机',capabilities:[{...cap,tool:'dsh',installed:true}, {...cap,tool:'codex',installed:true}]};
  const second={...node,id:'second-node',name:'目标主机',capabilities:[{...cap,tool:'claude',installed:true}]};
  const own={...centerSnapshot,nodes:[first,second]};
  render(<Agents {...props} snapshot={own}/>);
  fireEvent.click(screen.getByText('主机设置'));
  fireEvent.click(screen.getByText('配置调度权限'));
  expect(screen.getByLabelText('节点名称')).toHaveProperty('value',first.name);
  expect(screen.getAllByRole('button',{name:'删除节点'})).toHaveLength(1);
  fireEvent.click(directory().getByRole('button',{name:/^codex/}));
  expect(screen.getByLabelText('节点名称')).toHaveProperty('value',first.name);
  fireEvent.click(directory().getByRole('button',{name:/^claude/}));
  expect(screen.queryByLabelText('节点名称')).toBeNull();
  fireEvent.click(screen.getByText('配置调度权限'));
  expect(screen.getByLabelText('节点名称')).toHaveProperty('value',second.name);
  expect(screen.getAllByRole('button',{name:'删除节点'})).toHaveLength(1);
  expect(error.mock.calls.some(args=>args.join(' ').includes('same key'))).toBe(false);
});
