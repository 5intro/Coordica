import { useEffect,useState } from 'react';
import { type Node } from '../api.generated';
import { ApiClient, messageOf } from '../api/client';
import { type NodeTestPermission, validTestPermission } from '../api/nodeTests';
import { Feedback, Field } from '../components/ui';
import { useAction } from '../hooks/useAction';

export function NodeOwnTestPermission({node,client,refresh,stale,supported}:{node:Node;client:ApiClient;refresh:()=>void;stale?:boolean;supported?:boolean}) {
  const [open,setOpen]=useState(false);
  const [permission,setPermission]=useState<NodeTestPermission>();
  const [enabled,setEnabled]=useState(false);
  const [error,setError]=useState('');
  const [loading,setLoading]=useState(false);
  const [revision, setRevision]=useState(0);
  const action=useAction(refresh);
  const path=`/nodes/${encodeURIComponent(node.id)}/tests/permission`;
  useEffect(()=>{
    if(!open || stale || !supported) return;
    const controller=new AbortController(); setLoading(true);setError('');setPermission(undefined);
    void client.read<NodeTestPermission>(path,controller.signal).then(result=>{
      if(controller.signal.aborted)return;
      if(!validTestPermission(result,node.id)) throw Error('节点测试权限回执身份不匹配。');
      setPermission(result);setEnabled(result.enabled);
    }).catch(error=>{if(!controller.signal.aborted)setError(messageOf(error));}).finally(()=>{if(!controller.signal.aborted)setLoading(false);});
    return ()=>controller.abort();
  },[open,stale,supported,path,client,node.id,revision]);
  if(!supported)return null;
  return <section className="detail-section" aria-label="本机测试授权">
    <h3>Runner 自主管理测试</h3>
    <p>合法已配对且存在项目时默认启用；Owner 可关闭或恢复。只允许该节点管理自己实际领取任务的测试定义与真实检查回执；不授予修改项目门禁、其他节点记录或任意命令执行权限。</p>
    {!open?<button type="button" className="secondary" onClick={()=>setOpen(true)}>读取节点测试权限</button>:<>
      {loading&&<p role="status">正在核对节点测试权限…</p>}
      {permission&&<><p>当前：{permission.enabled?'已授权':'未授权'} · v{permission.version}</p>
        <Field label="允许该 Runner 管理自己的测试"><input type="checkbox" checked={enabled}
          disabled={stale||node.revoked||action.busy} onChange={event=>setEnabled(event.target.checked)}/></Field>
        <button type="button" className="primary" disabled={stale||node.revoked||action.busy||enabled===permission.enabled} onClick={()=>void action.execute(async()=>{
          const value=await client.write<NodeTestPermission>(path,{expected_version:permission.version,enabled},undefined,{},
            result=>validTestPermission(result,node.id)&&result.version===permission.version+1&&result.enabled===enabled);
          setPermission(value);setEnabled(value.enabled);
        },'节点测试权限已保存。以 Runner 后续权限核验为准。')}>保存节点测试权限</button></>}
      <button type="button" className="text-button" disabled={loading||action.busy} onClick={()=>setRevision(n=>n+1)}>刷新节点测试权限</button>
    </>}
    <Feedback error={error||action.error} notice={action.notice}/>
  </section>;
}
