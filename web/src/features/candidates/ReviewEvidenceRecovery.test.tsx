import { render,screen,fireEvent,waitFor } from '@testing-library/react';
import { expect,it,vi } from 'vitest';
import { ApiClient } from '../../api/client';
import type { Candidate, Snapshot } from '../../api.generated';
import { centerSnapshot } from '../../test/connectionInfo';
import { localTask,localRun } from '../../test/nodeSnapshot';
import { ReviewEvidenceRecovery } from './ReviewEvidenceRecovery';
import { ReviewExecutionComparison } from './ReviewExecutionComparison';

const sha='a'.repeat(40);
const task={...localTask,hold_reason:'human_decision',state:'awaiting_integration',current_candidate_id:'c',current_run_id:'',generation:3,max_retries:2,retries:0,authorization_version:5};
const candidate:Candidate={id:'c',version:4,task_id:task.id,source_run_id:'producer',authorization_version:5,policy_version:1,baseline_version:1,baseline_digest:'baseline',state:'rejected',base:sha,head:sha,main:sha,commit:sha,detail:'missing receipt',protected:false,approved_commit:'',checks:[],created_at:'',review:{run_id:'review',candidate:sha,verdict:'blocked',summary:'Need prior receipt',findings:[],issues:[],recovery:{category:'evidence_missing',reason:'Center receipt is missing from reviewer context'}}};
const run={...localRun,id:'review',kind:'review',state:'succeeded',quiescent:true,finished_at:'2027-01-01T01:00:00Z',base:sha,candidate_id:'c',generation:3};
const snapshot:Snapshot={...centerSnapshot,tasks:[task],candidates:[candidate],runs:[run]};
it('explicitly requests same fixed evidence re-review with exact versions, never approves candidate',async()=>{
 const client=new ApiClient('owner');
 const write=vi.spyOn(client,'write').mockResolvedValue({...task,hold_reason:'paused',retries:1});
 vi.spyOn(window,'confirm').mockReturnValue(true);
 const view=render(<ReviewEvidenceRecovery candidate={candidate} snapshot={snapshot} client={client} refresh={vi.fn()}/>);
 expect(write).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole('button',{name:'补取证据并复审原候选'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith('/tasks/'+task.id+'/retry-review-evidence',expect.objectContaining({expected_version:task.version,expected_candidate_id:'c',expected_candidate_version:4,expected_commit:sha,review_run_id:'review'})));
 view.rerender(<ReviewEvidenceRecovery candidate={candidate} snapshot={{...snapshot,tasks:[{...task,retries:2}]}} client={client} refresh={vi.fn()}/>);
 expect(screen.getByRole<HTMLButtonElement>('button',{name:'补取证据并复审原候选'}).disabled).toBe(true);
});
it('shows registered and independent failed preparation / compatibility success distinctly',()=>{
 const current={...candidate,check_run_id:'check',check_plan:{digest:'plan',policy_version:1,checks:[{name:'unit',command:'node',args:['--test','src/a.test.js','--token','fixture-value'],timeout_seconds:10}]}};
 const validation={...localRun,id:'check',kind:'validation',state:'succeeded',node_id:'center',base:sha,candidate_id:'c',check_plan_digest:'plan',check_results:[{name:'unit',passed:true,exit_code:0,output:'Node.js v22.11.0\n# tests 1\n',duration_seconds:1}]};
 const obs={command_sha256:'b'.repeat(64),output_sha256:'c'.repeat(64),subject:'review_sandbox',runtime:'node v22.11.0',parameters:['--test'],exact_test_args:['--test','src/a.test.js'],exit_code:1,result:'preparation_failed',path_category:'parent_resolution',assertion_evidence:'not_observed'};
 render(<ReviewExecutionComparison candidate={current} snapshot={{...snapshot,runs:[validation,{...run,review_command_observations:[obs,{...obs,exit_code:0,result:'command_passed',path_category:'unknown',assertion_evidence:'test_cases_reported',exact_test_args:['--preserve-symlinks','--test','src/a.test.js']}]}]}}/>);
 expect(screen.getByText(/注册运行时：v22.11.0/)).toBeTruthy();
 expect(screen.getByText(/沙箱准备失败/)).toBeTruthy();
 expect(screen.getByText(/命令退出 0（不代表原注册检查）/)).toBeTruthy();
 expect(screen.getByText(/--preserve-symlinks/)).toBeTruthy();
 expect(screen.queryByText(/fixture-value/)).toBeNull();
});
