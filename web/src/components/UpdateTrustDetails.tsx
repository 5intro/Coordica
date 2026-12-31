type PublicTrust = { source: string; fingerprint?: string };
type PublicBuild = { commit: string; clean: boolean; platform: string; tag?: string };
export type SupervisorTrust = { state: string; build?: PublicBuild; trust?: PublicTrust };
const labels: Record<string, string> = {
  builtin: '内置可信公钥', configured: '启动时显式配置的公钥',
  locally_provided: '本地启动器提供的公钥', empty_override: '启动公钥覆盖为空',
  invalid_override: '启动公钥覆盖格式无效', missing_builtin: '缺少可信公钥',
};
function publicFingerprint(value?: string) {
  return value && /^[a-f0-9]{64}$/.test(value) ? value : undefined;
}
export function UpdateTrustDetails({ trust, supervisor, canActivate }: { trust?: PublicTrust; supervisor?: SupervisorTrust; canActivate?: boolean }) {
  const source = trust && labels[trust.source];
  const fingerprint = publicFingerprint(trust?.fingerprint);
  const state = supervisor?.state;
  const parent = supervisor?.build;
  const revision = parent?.commit && /^[a-f0-9]{40}$/.test(parent.commit) ? parent.commit.slice(0, 8) : undefined;
  const parentTag = parent?.tag && /^v[0-9A-Za-z][0-9A-Za-z._-]{0,79}$/.test(parent.tag) ? parent.tag : undefined;
  const parentLabel = supervisor?.trust && labels[supervisor.trust.source];
  return <details className="update-trust-details">
    <summary>可信发布与监督器</summary>
    <small>当前程序信任来源：{source || '当前版本未提供可核实的来源'}</small>
    {fingerprint && <small>公开公钥 SHA-256 指纹：<code>{fingerprint}</code></small>}
    <small>监督状态：{state === 'managed' ? '本机监督器已报告' : state === 'foreground' ? '普通前台启动（无安装监督器）' : state === 'legacy_or_unknown' ? '监督器版本未知（旧版未报告）' : state === 'diagnostic_unverified' ? '监督器诊断未核验' : canActivate ? '已提供安装入口，版本未知' : '未确认监督器'}</small>
    {state === 'managed' && <>
      <small>监督器版本：{parentTag || '源码构建'}{revision && ` · ${revision}`}{!parent?.clean && '（构建身份未核实）'}</small>
      {parentLabel && <small>监督器信任来源：{parentLabel}</small>}
    </>}
    <small>{canActivate ? '安装仍须经过签名、制品与安全停机核验。' : '当前仅可检查与验证；安装须按原数据和启动参数启用独立监督器。'}</small>
    {state === 'legacy_or_unknown' && <small>不要仅因新程序内置公钥就删除旧监督器的启动配置。</small>}
    <a href="https://github.com/5intro/Coordica/blob/main/examples/acceptance/UPDATE-CHANNEL.md" target="_blank" rel="noreferrer">信任与监督器恢复说明 ↗</a>
  </details>;
}
