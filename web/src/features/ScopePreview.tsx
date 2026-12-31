import { useState } from 'react';
import type { ApiClient } from '../api/client';
import { messageOf } from '../api/client';
import { scopeLines } from './taskScopeInput';

export type ScopePreviewSnapshot = { scope_preview_supported?: boolean };
export type ScopePreviewIssue = { line?: number; path?: string; category?: string; message: string; suggestions?: string[] | null };
export type ScopePreviewResponse = {
  paths?: string[] | null; warnings?: { kind: string; path: string; detail: string }[] | null;
  blocked_paths?: string[] | null; complete: boolean; issues?: ScopePreviewIssue[] | null;
  added_paths?: string[] | null; removed_paths?: string[] | null;
  check_matches?: { name: string; paths?: string[] | null; matched: boolean; detail?: string }[] | null;
  conflicts?: { path: string; task_id: string; detail?: string }[] | null; base_commit?: string;
};
type Input = { task_id?: string; expected_version?: number; allowed_paths: string[] };
type Checked = { input: string; data: ScopePreviewResponse };

export function useScopePreview(client: ApiClient, paths: string, taskID?: string, version?: number) {
  const body: Input = { ...(taskID ? { task_id: taskID, expected_version: version } : {}), allowed_paths: scopeLines(paths) };
  const input = JSON.stringify(body);
  const [checked, setChecked] = useState<Checked>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const current = checked?.input === input ? checked.data : undefined;
  async function check() {
    if (busy) return;
    setBusy(true); setError(''); setChecked(undefined);
    try {
      const response = await client.query<ScopePreviewResponse>('/task-scope/preview', body);
      if (!response || typeof response.complete !== 'boolean') throw new Error('中心未返回有效的预览证据。');
      setChecked({ input, data: response });
    } catch (err) { setError(messageOf(err)); }
    finally { setBusy(false); }
  }
  return { current, busy, error, check, changed: Boolean(checked && !current), blocked: Boolean(current && (current.issues?.length || current.blocked_paths?.length)) };
}

const kindLabels: Record<string,string> = {
  implementation: '候选实现', test: '测试入口', contract: '接口契约', migration: '数据迁移', documentation: '文档',
  shared_contract: '共享接口契约', shared_migration: '共享数据迁移', shared_route: '共享入口路由', cross_module: '跨模块范围', syntax: '路径语法', sensitive: '敏感路径', sensitive_omitted: '敏感路径已排除', link: '链接或子模块', empty_pattern: '尚无匹配文件', cross_module_dependency: '跨模块引用', tree_unavailable: '固定树不可用或变化', directory_literal: '目录需明确文件范围', new_file: '拟新增文件',
  shared: '共享文件', conflict: '共享冲突', dependency: '引用依赖', protected: '受保护路径', permission: '权限差异', check: '检查入口', changed: '已有差异',
};

function ScopeEntries({ title, entries }: { title: string; entries?: string[] | null }) {
  if (!entries?.length) return null;
  return <div><strong>{title}</strong><ul>{entries.map((path,index) => <li key={index}><code>{path || '（空行）'}</code></li>)}</ul></div>;
}

export function ScopePreviewPanel({ preview, disabled = false }: { preview: ReturnType<typeof useScopePreview>; disabled?: boolean }) {
  const result = preview.current;
  return <section aria-label="范围预览" className="form-stack">
    <p className="muted">只读分析，不会改动权限、执行命令或批准申请。当前范围、建议路径与检查入口分别列出，建议不会自动加入允许路径。</p>
    <button type="button" disabled={disabled || preview.busy} onClick={() => void preview.check()}>{preview.busy ? '预览中…' : '预览范围与影响'}</button>
    {preview.changed && <p className="hold">输入或任务版本已变化，上一份预览不再适用。</p>}
    {preview.error && <p className="hold" role="alert">{preview.error}</p>}
    {result && <div className="form-stack">
      <p>{result.complete ? '中心返回静态检查结果（不代表授权）' : '预览不完整，仍需核对仓库和规则；不得视为通过。'}</p>
      {result.base_commit && <p>分析基线：<code>{result.base_commit}</code></p>}
      <ScopeEntries title="扫描匹配的路径（非授权）" entries={result.paths} />
      <ScopeEntries title="新增权限" entries={result.added_paths} />
      <ScopeEntries title="移除权限" entries={result.removed_paths} />
      <ScopeEntries title="被拒绝或不允许的路径" entries={result.blocked_paths} />
      {!!result.issues?.length && <section><h4>逐行校验与具体修复建议</h4>{result.issues.map((issue,i) => <article key={i}>
        <p className="hold">{issue.line ? `第 ${issue.line} 行：` : ''}{issue.path && <code>{issue.path} · </code>}{issue.message}</p>
        <ScopeEntries title="可核对的具体文件候选（不会自动添加）" entries={issue.suggestions} />
      </article>)}</section>}
      {!!result.warnings?.length && <section><h4>影响候选（待人工核对）</h4>{result.warnings.map((warning,i) => <p key={i}><strong>{kindLabels[warning.kind] ?? warning.kind}</strong> · <code>{warning.path}</code> · {warning.detail}</p>)}</section>}
      {!!result.check_matches?.length && <section><h4>检查命令与路径匹配（不授予写权限）</h4>{result.check_matches.map((check,i) =>
        <article key={i}><p>{check.name}：{check.matched ? '命中检查配置' : '未命中检查配置'}{check.detail && ` · ${check.detail}`}</p><ScopeEntries title="检查相关路径" entries={check.paths}/></article>)}</section>}
      {!!result.conflicts?.length && <section><h4>可能的共享冲突</h4><p>请核对并行分支、合并顺序和前置任务；此处不自动转派、不改变依赖。</p>{result.conflicts.map((conflict,i) =>
        <p key={i}><code>{conflict.path}</code> · <a href={`#tasks?id=${encodeURIComponent(conflict.task_id)}`}>{conflict.task_id}</a> {conflict.detail}</p>)}</section>}
    </div>}
  </section>;
}
