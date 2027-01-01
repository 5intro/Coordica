import type { NodeTestExecutionsPage } from '../api.generated';
import type { NodeSnapshot, TestExecution } from '../api.generated';
import { ApiClient, ApiError } from './client';

export type NodeTestPermission = { node_id: string; version: number; enabled: boolean };
export type NodeTestEvidence = { state: 'pending'|'passed'|'failed'; run_id?: string; check_name?: string; commit?: string; source?: 'run'|'node_delivery'; delivery_id?:string };
export type NodeTest = {
  id: string; node_id: string; task_id: string; version: number; name: string; description: string;
  procedure: string; expected_result: string; enabled: boolean; run_id?: string; check_name?: string; delivery_id?:string;
  evidence?: NodeTestEvidence;
};
export type NodeTestDraft = Omit<NodeTest,'node_id'|'version'|'evidence'>;
export type NodeTestCheckRef = { task_id:string; run_id:string; delivery_id?:string; check_name:string; commit:string; state:'passed'|'failed'; source:'run'|'node_delivery' };
export type NodeTestPage = { permission: NodeTestPermission; tests: NodeTest[]; checks:NodeTestCheckRef[]; executions?:TestExecution[] | null };

export function nodeTestsSupported(value: unknown): boolean {
  const snapshot=value as { workspace_access?: {capabilities?: string[] | null}|null; node_tests_supported?: boolean };
  return snapshot?.node_tests_supported === true || !!snapshot.workspace_access?.capabilities?.includes('read_own_tests');
}

export function nodeTestsAllowed(snapshot: NodeSnapshot, capability: 'read_own_tests'|'manage_own_tests'): boolean {
  const access = (snapshot as NodeSnapshot & {workspace_access?: {role:string;node_id?:string;capabilities?:string[] | null}}).workspace_access;
  return !snapshot.node.revoked && !!access && access.role==='node' && access.node_id===snapshot.node.id
    && !!access.capabilities?.includes(capability);
}
const invalid = () => new ApiError('invalid_response','本机测试回执身份或格式无法核对。');

export function validTestPermission(value: NodeTestPermission|undefined, nodeID:string) {
  return !!value && value.node_id===nodeID && Number.isSafeInteger(value.version) && value.version>=0 && typeof value.enabled==='boolean';
}

function validNodeTest(value: NodeTest|undefined, nodeID:string): value is NodeTest {
  return !!value && value.node_id===nodeID && !!value.id && typeof value.id==='string' && !!value.task_id && typeof value.task_id==='string'
    && Number.isSafeInteger(value.version) && value.version>0 && typeof value.enabled==='boolean'
    && [value.name,value.description,value.procedure,value.expected_result].every(v=>typeof v==='string')
    && (!value.run_id || typeof value.run_id==='string') && (!value.check_name || typeof value.check_name==='string')
    && (!value.evidence || (['passed','failed'].includes(value.evidence.state) && value.evidence.run_id===value.run_id
      && value.evidence.check_name===value.check_name && !!value.run_id && !!value.check_name
      && /^(?:[a-f0-9]{40}|[a-f0-9]{64})$/.test(value.evidence.commit??'')
      && value.evidence.source===(value.delivery_id?'node_delivery':'run')));
}

/** Dedicated local endpoint only; browser never receives node or Owner credentials. */
export class NodeTestsClient {
  private readonly client = new ApiClient('');
  async read(nodeID:string, signal?:AbortSignal) {
    const result=await this.client.read<NodeTestPage>('/local/tests',signal);
    if (!result || !validTestPermission(result.permission,nodeID) || !Array.isArray(result.tests) || !Array.isArray(result.checks)
      || result.checks.some(check=>!check || !check.task_id || !check.run_id || !check.check_name || !check.commit || !['run','node_delivery'].includes(check.source) || !['passed','failed'].includes(check.state))
      || result.tests.some(test=>!validNodeTest(test,nodeID)) || new Set(result.tests.map(test=>test.id)).size!==result.tests.length
      || (result.executions != null && (!Array.isArray(result.executions) || result.executions.some(e=>!e || e.node_id!==nodeID || !e.task_id || !e.run_id || !e.id || e.detail || !e.checks?.length || e.checks.some(c=>c.output))))
      || !result.permission.enabled && (result.tests.length || result.checks.length || result.executions?.length)) throw invalid();
    return result;
  }
  async readExecutions(nodeID:string, after='',signal?:AbortSignal) {
    const result=await this.client.read<NodeTestExecutionsPage>('/local/test-executions'+(after?'?after='+encodeURIComponent(after):''),signal);
    if(!result||!validTestPermission(result.permission,nodeID)||!Array.isArray(result.executions)||result.executions.length>64
      ||result.executions.some(e=>!e||e.node_id!==nodeID||!e.task_id||!e.run_id||!e.id||e.detail||!e.checks?.length||e.checks.some(c=>c.output))
      ||new Set(result.executions.map(e=>e.id)).size!==result.executions.length
      ||(result.next_cursor!=null&&(typeof result.next_cursor!=='string'||result.next_cursor.length>2048||result.next_cursor===after||!result.executions.length))
      ||!result.permission.enabled&&(result.executions.length||result.next_cursor)) throw invalid();
    return result;
  }
  async save(nodeID:string, permissionVersion:number, expectedVersion:number, test:NodeTestDraft) {
    return this.client.write<NodeTest>('/local/tests',{permission_version:permissionVersion,expected_version:expectedVersion,test},undefined,
      {'X-Coordica-Local':'1'},result=>validNodeTest(result,nodeID) && result.id===test.id && result.task_id===test.task_id
      && result.version===expectedVersion+1 && result.name===test.name && result.description===test.description
      && result.procedure===test.procedure && result.expected_result===test.expected_result && result.enabled===test.enabled
      && (result.run_id??'')===(test.run_id??'') && (result.check_name??'')===(test.check_name??'')
      && (result.delivery_id??'')===(test.delivery_id??'') && (!!result.evidence===!!test.run_id),nodeID);
  }
}
