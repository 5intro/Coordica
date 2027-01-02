import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiClient, ApiError } from '../api/client';
import { nodeSnapshot } from '../test/nodeSnapshot';
import { FormalExecutionDiagnostic, formalDiagnosticReadTimeoutMs } from './FormalExecutionDiagnostic';

const windows=nodeSnapshot.node;
const baseReport={basic_ready:false,ready:false,code:'',process_exit:0,tree_stopped:false,command_verified:false,approval_observation:''};
const idle={state:'idle',report:baseReport};
const complete={state:'complete',role:'implement',report:{...baseReport,basic_ready:true,ready:true,code:'ready',tree_stopped:true,command_verified:true,approval_observation:'matches'}};
const retry=()=>screen.getByRole('button',{name:'重试读取诊断状态（不运行模型）'});
const start=()=>screen.getByRole('button',{name:'运行正式诊断'}) as HTMLButtonElement;
const api=()=>{const client=new ApiClient('');return {client,read:vi.spyOn(client,'read'),write:vi.spyOn(client,'write')};};
afterEach(()=>vi.useRealTimers());

describe('Windows formal diagnostic visibility',()=>{
 for (const [status,code,text] of [[403,'forbidden','无权读取本机正式诊断（HTTP 403）'],[404,'unavailable','本机正式诊断接口未提供（HTTP 404）'],[504,'timeout','读取本机正式诊断状态超时（HTTP 504）']] as const){
  it('retains the entry with safe reason after HTTP '+status,async()=>{
   const {client,read,write}=api();read.mockRejectedValue(new ApiError(code,'secret-token raw backend error',status));
   render(<FormalExecutionDiagnostic node={windows} client={client}/>);
   expect(screen.getByRole('heading',{name:'正式 Codex 执行诊断'})).toBeTruthy();
   expect((await screen.findByRole('alert')).textContent).toContain(text);
   expect(screen.queryByText(/secret-token/)).toBeNull();expect(start().disabled).toBe(true);
   fireEvent.click(retry());await waitFor(()=>expect(read).toHaveBeenCalledTimes(2));expect(write).not.toHaveBeenCalled();
  });
 }
 it('distinguishes invalid response and retains last confirmed result/time while retrying only reads',async()=>{
  const {client,read,write}=api();read.mockResolvedValueOnce(complete).mockResolvedValueOnce({state:'complete',report:{ready:true}}).mockResolvedValue(idle);
  render(<FormalExecutionDiagnostic node={windows} client={client}/>);
  await screen.findByText(/正式命令已核验/);expect(start().disabled).toBe(false);
  fireEvent.click(retry());expect((await screen.findByRole('alert')).textContent).toContain('返回格式无效');
  expect(screen.getByText(/上次成功读取本机诊断状态/)).toBeTruthy();expect(screen.getByText(/上次完成结果（历史记录/)).toBeTruthy();expect(screen.getByText(/正式命令已核验/)).toBeTruthy();expect(start().disabled).toBe(true);
  fireEvent.click(retry());await screen.findByText('本机尚无正式诊断结果。');expect(screen.getByText(/上次完成结果（历史记录/)).toBeTruthy();expect(start().disabled).toBe(false);expect(write).not.toHaveBeenCalled();
 });
 it('times out a hung read and permits a new GET without starting diagnostics',async()=>{
  vi.useFakeTimers();const {client,read,write}=api();read.mockImplementationOnce(()=>new Promise(()=>{})).mockResolvedValue(idle);
  render(<FormalExecutionDiagnostic node={windows} client={client}/>);
  await act(async()=>{await vi.advanceTimersByTimeAsync(formalDiagnosticReadTimeoutMs);});
  expect(screen.getByRole('alert').textContent).toContain('读取本机正式诊断状态超时');expect(start().disabled).toBe(true);
  await act(async()=>{fireEvent.click(retry());});expect(screen.getByText('本机尚无正式诊断结果。')).toBeTruthy();expect(write).not.toHaveBeenCalled();
 });
 it('launches a short model diagnostic only on a deliberate click after successful read',async()=>{
  const {client,read,write}=api();read.mockResolvedValue(idle);write.mockResolvedValue({...idle,state:'running',role:'review'});
  render(<FormalExecutionDiagnostic node={windows} client={client}/>);await screen.findByText('本机尚无正式诊断结果。');
  fireEvent.change(screen.getByRole('combobox',{name:'诊断角色'}),{target:{value:'review'}});expect(write).not.toHaveBeenCalled();
  fireEvent.click(start());await waitFor(()=>expect(write).toHaveBeenCalledTimes(1));
  expect(write.mock.calls[0].slice(0,4)).toEqual(['/local/formal-execution',{role:'review',model:'',effort:''},undefined,{'X-Coordica-Local':'1'}]);
 });
 it('shows permission or remote-local restriction without fetching or triggering a model and hides on non-Windows',()=>{
  const {client,read,write}=api();const v=render(<FormalExecutionDiagnostic node={windows} client={client} allowed={false} blockedReason="Owner 未授权读取本机能力"/>);
  expect(screen.getByText('Owner 未授权读取本机能力')).toBeTruthy();expect(screen.queryByRole('button',{name:'运行正式诊断'})).toBeNull();expect(read).not.toHaveBeenCalled();expect(write).not.toHaveBeenCalled();
  v.rerender(<FormalExecutionDiagnostic node={{...windows,platform:'linux/amd64'}} client={client}/>);expect(screen.queryByRole('heading',{name:'正式 Codex 执行诊断'})).toBeNull();expect(read).not.toHaveBeenCalled();
 });
});
