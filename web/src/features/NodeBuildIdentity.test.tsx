import { render, screen } from '@testing-library/react';
import { it, expect } from 'vitest';
import { NodeBuildIdentity } from './NodeBuildIdentity';
import { nodeSnapshot } from '../test/nodeSnapshot';

it('shows separately reported historical evidence without treating it as current readiness',()=>{
 const at='2027-01-02T02:00:00Z';
 render(<NodeBuildIdentity stale node={{...nodeSnapshot.node,platform:'windows-amd64',
  runtime_identity:{tag:'v0.2.6-p3.14',commit:'a'.repeat(40),sha256:'b'.repeat(64),platform:'windows-amd64',clean:true,observed_at:at,signature_match:'matches_signed_artifact'},
  codex_diagnostics:{source:'appx_store',cli:'0.180.0-alpha.5.1',desktop_version:'1.2.3.4',last_discovery_at:at,roles:[{role:'implement',last_command_success_at:at}]}
 }}/>);
 expect(screen.getByText(/最后一次成功发现/)).toBeTruthy();
 expect(screen.getByText(/开发：真实命令成功 2027/)).toBeTruthy();
 expect(screen.getByText(/审查：真实命令成功 未记录/)).toBeTruthy();
 expect(screen.getByText(/历史时间不代表当前可执行/)).toBeTruthy();
 expect(screen.getByRole('button',{name:'导出脱敏诊断',hidden:true})).toBeTruthy();
});
