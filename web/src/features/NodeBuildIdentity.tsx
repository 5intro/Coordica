import type {Node} from '../api.generated';
const sourceLabels:Record<string,string>={appx_store:"Microsoft Store 当前用户包",signed_path:"已验签独立 CLI",explicit:"本机指定入口",path:"PATH",desktop:"桌面安装"};
function exportHistory(node:Node){
 const data={node_id:node.id,platform:node.platform,runtime_identity:node.runtime_identity,codex_diagnostics:node.codex_diagnostics,formal_execution:node.formal_execution,execution_preflights:node.execution_preflights};
 const url=URL.createObjectURL(new Blob([JSON.stringify(data,null,2)],{type:"application/json"}));const a=document.createElement("a");a.href=url;a.download="coordica-codex-diagnostics.json";a.click();URL.revokeObjectURL(url);
}
export function NodeBuildIdentity({node,stale}:{node:Node;stale:boolean}){
  const info=node.runtime_identity;
  const d=node.codex_diagnostics;
  if(!/^windows(?:[\/-]|$)/i.test(node.platform))return null;
  if(!info)return <p className="muted">Runner 实际版本、构建和摘要尚未上报（旧节点继续沿用原联机协议）。</p>;
  const labels:Record<string,string>={matches_signed_artifact:'上报摘要与官方签名制品匹配',mismatch:'与官方签名制品不匹配',invalid_manifest:'官方清单签名或元数据未验证',source_or_unknown:'源码构建或版本未知',unverified:'尚未取得签名清单'};
  return <details className="run-detail"><summary>{stale?'上次报告 · ':''}Runner {info.tag||'源码构建'} · {labels[info.signature_match]||'未验证'}</summary>
  <p>提交 <code>{info.commit||'未知'}</code></p><p>程序 SHA-256 <code>{info.sha256||'未知'}</code></p><p>记录时间 {info.observed_at}。签名匹配仅验证节点上报的摘要，不是远程设备完整性证明。</p>
  {d&&<section><h4>Codex 历史诊断</h4><p>来源 {sourceLabels[d.source??""]||"未核实"} · CLI {d.cli||"未知"}{d.desktop_version&&" · 桌面 "+d.desktop_version} · 发现状态 {d.discovery_code||"未知"}</p><p>最后一次成功发现 {d.last_discovery_at||"未记录"}</p>{["implement","review"].map(role=>{const h=d.roles?.find(r=>r.role===role);return <p key={role}>{role==="implement"?"开发":"审查"}：真实命令成功 {h?.last_command_success_at||"未记录"}；正式诊断成功 {h?.last_diagnostic_success_at||"未记录"}</p>})}<small>历史时间不代表当前可执行或业务测试通过。仅展示本机报告的有限信息。</small><button type="button" onClick={()=>exportHistory(node)}>导出脱敏诊断</button></section>}</details>;
}
