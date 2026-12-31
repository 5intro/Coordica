import { describe, expect, it } from 'vitest';
import { runnerAllows, validRunnerAccess } from './workspaceAccess';
import { nodeSnapshot } from '../test/nodeSnapshot';

describe('own test capabilities are project-specific grants', () => {
  const access = { role:'node',node_id:nodeSnapshot.node.id,project_id:'fixture',
    capabilities:['read_own_tests','manage_own_tests'] };
  const snapshot = { ...nodeSnapshot, node_tests_supported:true, workspace_access:access };
  it('does not infer new authority from an old Center or from feature support alone', () => {
    expect(runnerAllows(nodeSnapshot,'manage_own_tests')).toBe(false);
    expect(runnerAllows({ ...nodeSnapshot,node_tests_supported:true },'read_own_tests')).toBe(false);
    expect(runnerAllows({ ...snapshot,workspace_access:{...access,capabilities:[]} },'manage_own_tests')).toBe(false);
    expect(runnerAllows({ ...snapshot,node_tests_supported:false },'manage_own_tests')).toBe(false);
  });
  it('requires exact authenticated node/project scope and explicit read plus write grant', () => {
    expect(runnerAllows(snapshot,'read_own_tests')).toBe(true);
    expect(runnerAllows(snapshot,'manage_own_tests')).toBe(true);
    expect(validRunnerAccess({ ...access,capabilities:['manage_own_tests'] },snapshot.node.id)).toBe(false);
    expect(validRunnerAccess({ ...access,project_id:undefined },snapshot.node.id)).toBe(false);
    expect(validRunnerAccess({ ...access,node_id:'other' },snapshot.node.id)).toBe(false);
  });
});
