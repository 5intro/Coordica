import type {Node} from '../api.generated';
export function NodeBuildIdentity({node,stale}:{node:Node;stale:boolean}){
  const info=node.runtime_identity;
  if(!/^windows(?:[\/-]|$)/i.test(node.platform))return null;
  if(!info)return <p className="muted">Runner 实际版本、构建和摘要尚未上报（旧节点继续沿用原联机协议）。</p>;
  const labels:Record<string,string>={matches_signed_artifact:'上报摘要与官方签名制品匹配',mismatch:'与官方签名制品不匹配',invalid_manifest:'官方清单签名或元数据未验证',source_or_unknown:'源码构建或版本未知',unverified:'尚未取得签名清单'};
  return <details className="run-detail"><summary>{stale?'上次报告 · ':''}Runner {info.tag||'源码构建'} · {labels[info.signature_match]||'未验证'}</summary>
  <p>提交 <code>{info.commit||'未知'}</code></p><p>程序 SHA-256 <code>{info.sha256||'未知'}</code></p><p>记录时间 {info.observed_at}。签名匹配仅验证节点上报的摘要，不是远程设备完整性证明。</p></details>;
}
