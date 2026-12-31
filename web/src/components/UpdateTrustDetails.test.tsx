import { fireEvent, render, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import { UpdateTrustDetails } from './UpdateTrustDetails';

it('distinguishes configured trust, foreground mode and unknown legacy supervisor', () => {
  const {rerender}=render(<UpdateTrustDetails trust={{source:'empty_override'}} supervisor={{state:'foreground'}}/>);
  fireEvent.click(screen.getByText('可信发布与监督器'));
  expect(screen.getByText(/启动公钥覆盖为空/)).toBeTruthy();
  expect(screen.getByText(/普通前台启动/)).toBeTruthy();
  expect(screen.getByText(/当前仅可检查与验证/)).toBeTruthy();
  rerender(<UpdateTrustDetails trust={{source:'configured',fingerprint:'a'.repeat(64)}} supervisor={{state:'legacy_or_unknown'}} canActivate/>);
  expect(screen.getByText(/监督器版本未知/)).toBeTruthy();
  expect(screen.getByText(/不要仅因新程序内置公钥/)).toBeTruthy();
  expect(screen.getByText('a'.repeat(64))).toBeTruthy();
});
it('reports the independent supervisor build and rejects unstructured metadata',()=>{
  const {rerender}=render(<UpdateTrustDetails trust={{source:'configured',fingerprint:'private-fixture'}} supervisor={{state:'managed',build:{tag:'v0.2.6',commit:'b'.repeat(40),platform:'windows-amd64',clean:true},trust:{source:'builtin'}}} canActivate/>);
  fireEvent.click(screen.getByText('可信发布与监督器'));
  expect(screen.getByText(/监督器版本：v0.2.6 · bbbbbbbb/)).toBeTruthy();
  expect(screen.getByText(/监督器信任来源：内置可信公钥/)).toBeTruthy();
  expect(screen.queryByText(/private-fixture/)).toBeNull();
  rerender(<UpdateTrustDetails trust={{source:'private-fixture'}} supervisor={{state:'diagnostic_unverified'}}/>);
  expect(screen.getByText(/监督器诊断未核验/)).toBeTruthy();
  expect(screen.queryByText(/private-fixture/)).toBeNull();
});
