import { useEffect, useState } from 'react';
import type { ApiClient } from '../api/client';

type FileView = {
  head:string; base:string; path:string; previous_path?:string; status:string;
  additions:number; deletions:number; changes:number; diff_url:string; diff_state:string; diff?:string; diff_redacted:boolean;
  source_url?:string; source_state:string; source_oid?:string; source?:string; source_redacted:boolean;
};
const messages:Record<string,string> = {
  patch_unavailable:'GitHub 未提供文本差异或文件为二进制',
  patch_incomplete:'文本差异计数、完整性或上限未通过，不展示截断内容',
  removed_from_head:'该文件已从 Head 删除，无当前源码',
  fork_source_unverified:'源仓库是外部 fork，未从该仓库读取源码',
  source_too_large:'源码超出预览上限',
  unsupported_source_type:'非普通文本 Git blob（含符号链接、子模块或二进制）',
  tree_incomplete:'Git 树不完整',
  source_incomplete:'源码不完整',
  source_digest_mismatch:'源码 Git 摘要不匹配',
  credential_detected:'检测到本机实际凭据，已拒绝返回该段正文',
  redacted_preview_too_large:'脱敏结果超出展示上限',
};
function original(url:string|undefined,label:string) {
  if(!url)return null;
  try {
    const u=new URL(url);
    if(u.protocol==='https:'&&u.hostname==='github.com'&&!u.username&&!u.password)return <a href={u.href} target="_blank" rel="noreferrer">{label}</a>;
  } catch { /* no arbitrary destinations */ }
  return null;
}
export function PRFilePreview({client,cardID,version,head,base,files,enabled}:{client:ApiClient;cardID:string;version:number;head:string;base:string;files:string[];enabled:boolean}) {
  const [request,setRequest]=useState<{path:string;key:string}>();
  const [result,setResult]=useState<FileView>();const [error,setError]=useState('');const [loading,setLoading]=useState(false);
  const key=[cardID,version,head,base].join(':');
  // A new selection or changed card retires the previous request; late
  // responses cannot reinsert a preview under the new displayed version.
  useEffect(()=>{
    setResult(undefined);setError('');setLoading(false);
    if(!enabled||!request||request.key!==key||!files.includes(request.path))return;
    const controller=new AbortController();let live=true;setLoading(true);
    const q=new URLSearchParams({path:request.path,head,base,version:String(version)});
    client.read<FileView>('/pr-inspection/'+encodeURIComponent(cardID)+'/file?'+q.toString(),controller.signal)
      .then(got=>{if(!live)return;if(got.head!==head||got.base!==base||got.path!==request.path)throw new Error('文件预览身份不匹配');setResult(got);})
      .catch(e=>{if(live&&!controller.signal.aborted)setError(e instanceof Error?e.message:'文件预览未核实');})
      .finally(()=>{if(live)setLoading(false);});
    return()=>{live=false;controller.abort()};
  },[client,enabled,key,request,cardID,head,base,version]);
  if(!files.length)return null;
  return <section className="panel" aria-label="固定 PR 文件预览">
    <h4>文件详情（只读、按需核验）</h4>
    <p className="muted">差异按 GitHub PR 合并基点语义显示；当前源码独立按 Head Git blob 摘要核验。正文只在本机 Owner 页面临时展示，脱敏不保证识别全部私密信息，不送入 Agent。</p>
    {!enabled&&<p role="status">当前观察未核实、项目暂停或巡检未启用，暂不可读取文件预览。</p>}
    <ul>{files.map((f,i)=><li key={i}><button disabled={!enabled} aria-pressed={request?.path===f&&request.key===key} onClick={()=>setRequest({path:f,key})}>{f}</button></li>)}</ul>
    {request?.key===key&&enabled&&<>
      {loading&&<p role="status">核对仓库、Head/Base、文件清单及 Git blob…</p>}
      {error&&<p role="alert">{error}</p>}
      {result&&result.path===request.path&&<>
        <h5>{result.path} {result.previous_path&&' ← '+result.previous_path} · {result.status} · +{result.additions} −{result.deletions}</h5>
        {original(result.diff_url,'打开 GitHub PR 原始差异')}
        <h5>文本差异</h5>
        {result.diff_state==='complete'?<>{result.diff_redacted&&<p>含脱敏片段，不能作为原始补丁应用。</p>}<pre style={{maxHeight:360,overflow:'auto'}}>{result.diff}</pre></>:<p>{messages[result.diff_state]??'未取得完整差异：'+result.diff_state}</p>}
        <h5>Head 固定源码</h5>
        {result.source_state==='complete'?<>{original(result.source_url,'打开固定源码原文')} · <code>{result.source_oid}</code>{result.source_redacted&&<p>已脱敏显示，并非原始 blob 字节。</p>}<pre style={{maxHeight:360,overflow:'auto'}}>{result.source}</pre></>:<p>{messages[result.source_state]??'未取得可信源码：'+result.source_state}</p>}
        <button onClick={()=>setRequest(undefined)}>关闭文件正文</button>
      </>}
    </>}
  </section>;
}
