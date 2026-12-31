import { render, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import { nodeSnapshot } from '../test/nodeSnapshot';
import { RunnerPreflightStatus } from './RunnerPreflightStatus';

it('distinguishes version-only discovery, read-write readiness and failed review isolation',() => {
 const windows = {...nodeSnapshot.node,platform:'windows/amd64'};
 const page = render(<RunnerPreflightStatus node={windows} stale={false}/>);
 expect(screen.getByText(/版本探测成功不代表可以执行/)).toBeTruthy();
 const reported = {...windows,execution_preflight_version:1,execution_preflights:[
   {tool:'codex',role:'implement',code:'ready',ready:true},
   {tool:'codex',role:'review',code:'windows_sandbox_readonly_violation',ready:false}
 ]};
 page.rerender(<RunnerPreflightStatus node={reported} stale={false}/>);
 expect(screen.getByText(/最近一次预检通过/)).toBeTruthy();
 expect(screen.getByText(/只读隔离校验失败/)).toBeTruthy();
 page.rerender(<RunnerPreflightStatus node={reported} stale/>);
 expect(screen.queryByText(/最近一次预检通过/)).toBeNull();
 expect(screen.getByText(/当前未核实/)).toBeTruthy();
});
