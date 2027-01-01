import { useState, type FormEvent } from 'react';
import type { Project, ExternalReviewPolicy, PublicationPolicy, Snapshot } from '../api.generated';
import { ExternalReviewSettings } from './ExternalReviewSettings';
import { ApiClient } from '../api/client';
import { Feedback, Field } from '../components/ui';
import { deliveryMode, NodeDeliveryCapabilities, type DeliveryMode, type DeliveryNode } from './NodeDelivery';
import { useAction } from '../hooks/useAction';
import { publicationPolicyLabel } from './PublicationResponsibility';
import { PublicationTransitionDetails, type PublicationTransitionPreview } from './PublicationTransitionPreview';

export function PublicationSettings({ project, client, refresh, nodes = [], nodeDeliverySupported = false, nodeCenterMergeSupported = false, snapshotStale = false, transitionSupported = false, snapshot }: { project: Project; client: ApiClient; refresh: () => void; nodes?: DeliveryNode[]; nodeDeliverySupported?: boolean; nodeCenterMergeSupported?: boolean; snapshotStale?: boolean; transitionSupported?: boolean; snapshot?: Snapshot }) {
  const action = useAction(refresh);
  const [delivery, setDelivery] = useState<DeliveryMode>(deliveryMode(project));
  const [mode, setMode] = useState(project.publication?.mode === 'github' ? 'github' : project.publication?.mode === 'review_only' ? 'review_only' : 'git');
  const [checks, setChecks] = useState((project.publication?.required_checks ?? []).join('\n'));
  const [version, setVersion] = useState(project.version);
  const [provider, setProvider] = useState<ExternalReviewPolicy | undefined>(project.publication?.review_providers?.[0]);
  const [preview, setPreview] = useState<{ value: PublicationTransitionPreview; draft: string }>();
  const [reason, setReason] = useState('');
  const [confirmedDigest, setConfirmedDigest] = useState('');
  const names = (provider?.kinds ?? []).map((kind) => provider?.check_names?.[kind]?.trim() ?? '');
  const sourceInvalid = mode === 'github' && provider && (!Number.isSafeInteger(provider.actor_id) || provider.actor_id < 1 || !Number.isSafeInteger(provider.app_id) || provider.app_id < 1 || !names.length || names.some((name) => !name || name === 'coordica/review' || /[\u0000\r\n]/.test(name)) || new Set(names).size !== names.length);
  const stale = version !== project.version || snapshotStale;
  const deliveryInvalid = mode !== 'review_only' && delivery !== 'center' && (!nodeDeliverySupported || mode !== 'github' ||
    delivery === 'node_center_merge' && !nodeCenterMergeSupported);
  const deliveryLabels: Record<DeliveryMode, string> = {
    center: 'Center 代测代传', node: '节点自主交付（旧策略：节点合并）',
    node_center_merge: '成员自测交付 · Center 最终合并',
  };
  const policy: PublicationPolicy = { mode, ...(mode === 'review_only' ? { delivery_mode: 'center' } : nodeDeliverySupported ? { delivery_mode: delivery } : {}), required_checks: mode === 'github' ? checks.split('\n').map(value => value.trim()).filter(Boolean) : [], ...(mode === 'github' && provider ? { review_providers: [provider] } : {}) };
  const invalidPolicy = Boolean(sourceInvalid || deliveryInvalid || mode === 'review_only' && !transitionSupported || mode === 'github' && !policy.required_checks?.length);
  const draftKey = JSON.stringify([project.id, version, policy]);
  const outdatedPreview = !!preview && (preview.draft !== draftKey || preview.value.project_version !== project.version || stale
    || !!snapshot && ((preview.value.tasks??[]).some(t=>snapshot.tasks?.find(x=>x.id===t.task_id)?.version!==t.task_version)
      || (preview.value.candidates??[]).some(c=>snapshot.candidates?.find(x=>x.id===c.candidate_id)?.version!==c.candidate_version)));
  async function submit(event: FormEvent) {
    event.preventDefault();
    if(invalidPolicy || stale || action.busy) return;
    if(transitionSupported){
      setPreview(undefined);setConfirmedDigest('');setReason('');
      await action.execute(async()=>{
        const value=await client.write<PublicationTransitionPreview>('/project/publication/preview',{expected_version:version,policy});
        if(!value||typeof value.digest!=='string'||!value.digest||typeof value.allowed!=='boolean'||value.project_version!==version||
          !value.current_policy||!value.requested_policy||typeof value.center_adapter_available!=='boolean')throw new Error('中心返回的变更预览无法核对，请重新读取。');
        setPreview({value,draft:draftKey});
      },'已获取变更影响，尚未改变发布策略。');
      return;
    }
    if(!project.paused)return;
    if (delivery !== deliveryMode(project) && (delivery === 'node_center_merge' || deliveryMode(project) === 'node_center_merge') &&
      !window.confirm('确认变更项目交付策略？已授权执行和历史交付证据不自动改写，仓库保护和独立审批仍然适用。')) return;
    await action.execute(async () => { const saved = await client.write<Project>('/project/publication', { expected_version: version, policy }); setVersion(saved.version); }, '发布方式已保存。');
  }
  const canConfirm=!!preview&&preview.value.allowed&&!(preview.value.blockers??[]).length&&!outdatedPreview&&!invalidPolicy&&project.paused&&confirmedDigest===preview.value.digest&&reason.trim().length>0;
  async function confirm(){
    if(!canConfirm||!preview||action.busy||!window.confirm('确认所核对的精确发布策略版本和变更影响？旧候选、审批和发布回执不会自动转为新的发布授权。'))return;
    await action.execute(async()=>{
      const saved=await client.write<Project>('/project/publication/confirm',{expected_version:version,policy,preview_digest:preview.value.digest,reason:reason.trim()});
      setVersion(saved.version);setPreview(undefined);setConfirmedDigest('');setReason('');
    },'发布方式变更已确认；保持项目暂停，重新核对执行和发布授权。');
  }
  return <section aria-labelledby="publication-settings"><h2 id="publication-settings">代码集成</h2><form className="settings-group" onSubmit={submit}>
    <div className="settings-row publication-mode-row"><label htmlFor="publication-mode">发布方式</label><select id="publication-mode" value={mode} onChange={(event) => setMode(event.target.value)}><option value="git">本地 Git / Git 远端</option><option value="github">GitHub PR</option>{(transitionSupported||mode==='review_only')&&<option value="review_only" disabled={!transitionSupported}>只审查，不发布</option>}</select></div>
    {(mode === 'github' || mode !== 'review_only' && delivery !== 'center') && <div className="settings-row"><label htmlFor="delivery-mode">交付责任</label>
      <select id="delivery-mode" value={delivery} disabled={!nodeDeliverySupported} onChange={(event) => setDelivery(event.target.value as DeliveryMode)}>
        <option value="center">{deliveryLabels.center}</option>
        {(nodeCenterMergeSupported || delivery === 'node_center_merge') && <option value="node_center_merge" disabled={!nodeDeliverySupported || !nodeCenterMergeSupported || mode !== 'github'}>{deliveryLabels.node_center_merge}（推荐）</option>}
        <option value="node" disabled={!nodeDeliverySupported || mode !== 'github'}>{deliveryLabels.node}</option>
      </select></div>}
    {mode === 'github' && !nodeDeliverySupported && <p className="muted">当前中心未报告自主交付能力，尚不可启用。</p>}
    {delivery !== 'center' && mode !== 'github' && mode !== 'review_only' && <p className="hold">节点自主交付仅支持 GitHub PR；请保留 GitHub 或显式切换回中心代测代传。</p>}
    {mode !== 'review_only' && delivery === 'node_center_merge' && !nodeCenterMergeSupported && <p className="hold">中心未报告成员自测、Center 合并的策略能力；保持原配置，升级并核验后再保存，不自动切换旧策略。</p>}
    {mode !== 'review_only' && delivery !== 'center' && <NodeDeliveryCapabilities project={project} nodes={nodes} mode={delivery} />}
    {mode !== 'review_only' && delivery === 'node' && nodeCenterMergeSupported && <p className="muted">旧策略保留既有配置并允许开发节点最终合并。不会自动迁移；若希望限制最终合并权仅属于 Center，请明确选择新策略。</p>}
    {mode === 'github' && <div className="settings-advanced"><label htmlFor="publication-checks">必需的 GitHub CI 检查</label><textarea id="publication-checks" rows={3} required value={checks} onChange={(event) => setChecks(event.target.value)} placeholder="每行一项，使用 GitHub 中的完整检查名称" /><small>同一任务复用一个 PR。中心另上报 coordica/review，不增加一轮人工批准。</small><details><summary>连接与分支条件</summary><p>{delivery !== 'center' ? '主责 Runner 用本机独立 GitHub 授权执行交付；Center 仍需可核对 GitHub 状态。' : 'GitHub API 和 Git 凭据只配置在中心主机。'}目标分支须强制必需检查、保持最新并约束管理员，包含这里的 CI 和 coordica/review；允许 merge commit。平台不会自动修改 GitHub 权限。</p></details></div>}
    {mode==='review_only'&&<p className="hold">仅允许保留开发、固定候选及审查记录；禁止新发布和合并。原审批不授权未来重新发布。</p>}
    {!transitionSupported&&<p className="muted">中心未报告正式发布迁移预览能力；旧版仅允许通过原静止检查配置一般策略，不迁移固定候选。</p>}
    {!project.paused && <p className="muted">{transitionSupported?'可先预览影响；暂停项目并核对停止证据才能确认变更。':'暂停项目后可修改。'}</p>}{stale && <p className="hold">项目版本已变化，请重新核对。</p>}
    {stale&&!snapshotStale&&<button type="button" className="text-button" onClick={()=>{if(!window.confirm('重新读取当前策略并丢弃未提交草稿？'))return;setMode(project.publication?.mode==='github'?'github':project.publication?.mode==='review_only'?'review_only':'git');setDelivery(deliveryMode(project));setChecks((project.publication?.required_checks??[]).join('\n'));setProvider(project.publication?.review_providers?.[0]);setVersion(project.version);setPreview(undefined);setReason('');setConfirmedDigest('');}}>重新读取当前策略</button>}
    {mode === 'github' && <ExternalReviewSettings value={provider} change={setProvider} />}
    <div className="settings-row"><span>当前：{publicationPolicyLabel(project.publication)}</span><button className="secondary" type="submit" disabled={action.busy || (!transitionSupported&&!project.paused) || stale || invalidPolicy}>{transitionSupported?'预览发布策略变更':'保存发布方式'}</button></div>
    {preview&&<><PublicationTransitionDetails preview={preview.value} stale={outdatedPreview}/>
      <Field label="变更批准原因"><textarea value={reason} onChange={e=>setReason(e.target.value)} maxLength={4096} rows={2}/></Field>
      <label className="checkbox"><input type="checkbox" disabled={outdatedPreview||!preview.value.allowed} checked={!outdatedPreview&&confirmedDigest===preview.value.digest} onChange={e=>setConfirmedDigest(e.target.checked?preview.value.digest:'')}/>我已核对上述版本、节点资格及在途执行和候选影响</label>
      <button type="button" className="primary" disabled={!canConfirm||action.busy} onClick={()=>void confirm()}>确认发布策略变更</button>
    </>}
    <Feedback {...action} />
  </form></section>;
}
