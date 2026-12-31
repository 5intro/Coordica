import type { NodeSnapshot, WorkspaceAccess } from '../api.generated';

const runnerCapabilities = [
  'read_assigned_tasks', 'read_own_runs', 'read_own_requirements',
  'read_own_receipts', 'read_shared_documents', 'read_own_capabilities', 'submit_requirement', 'read_own_tests', 'manage_own_tests',
] as const;
export type RunnerCapability = typeof runnerCapabilities[number];

// An older Center may omit this additive descriptor. That never changes
// the access surface: only the existing authenticated node APIs are used.
export function validRunnerAccess(access: WorkspaceAccess | null | undefined, nodeID: string): boolean {
  if (access == null) return true;
  if (!access || access.role !== 'node' || access.node_id !== nodeID || !nodeID
    || (access.project_id !== undefined && (typeof access.project_id !== 'string' || !access.project_id.trim()))
    || !Array.isArray(access.capabilities)) return false;
  const listed = new Set(access.capabilities);
  return listed.size === access.capabilities.length && (!listed.has('manage_own_tests') || listed.has('read_own_tests')) && access.capabilities.every(capability =>
    (runnerCapabilities as readonly string[]).includes(capability)
    && (!['submit_requirement', 'read_own_tests', 'manage_own_tests'].includes(capability) || Boolean(access.project_id)));
}

export function runnerAllows(snapshot: NodeSnapshot, capability: RunnerCapability): boolean {
  if (snapshot.node.revoked || !(runnerCapabilities as readonly string[]).includes(capability)) return false;
  const access = snapshot.workspace_access;
  if (!validRunnerAccess(access, snapshot.node.id)) return false;
  if (['submit_requirement','read_own_tests','manage_own_tests'].includes(capability) && !snapshot.project_name) return false;
  if (['read_own_tests','manage_own_tests'].includes(capability) && (access == null || snapshot.node_tests_supported !== true)) return false;
  return access == null ? true : access.capabilities?.includes(capability) === true;
}
