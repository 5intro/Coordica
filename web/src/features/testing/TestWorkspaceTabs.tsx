export function TestWorkspaceTabs<T extends string>({ tabs, selected, onChange }: {
  tabs: readonly (readonly [T,string])[]; selected: T; onChange: (tab: T)=>void;
}) {
  return <nav className="segmented" aria-label="测试中心视图">{tabs.map(([id,label])=>
    <button key={id} aria-pressed={selected===id} onClick={()=>onChange(id)}>{label}</button>)}</nav>;
}
