import { useRouteField } from '../../hooks/useRouteField';
import { Testing as SuiteTesting } from '../Testing';
import type { TestingProps } from '../Testing';
import { TestCases } from './TestCases';
import { SourceExplorer } from './SourceExplorer';
import { RequirementAcceptance } from './RequirementAcceptance';
import './catalog.css';
import { TestWorkspaceTabs } from './TestWorkspaceTabs';
import { TestExecutionHistory } from './TestExecutionHistory';

export function Testing(props: TestingProps) {
  const [run] = useRouteField('testing', 'run');
  const [tab, setTab] = useRouteField('testing', 'section', 'source');
  const current = run ? 'execution' : tab;
  if (!props.snapshot.project) return <SuiteTesting {...props} />;
  return <div className="testing-center test-workspace">
    <header className="testing-heading"><h1>测试中心</h1></header>
    <TestWorkspaceTabs tabs={([['source','测试资源管理器'],['cases','测试条目'],['execution','套件与执行'],['acceptance','需求验收与补测'],['records','执行记录']] as const)}
      selected={current} onChange={id=>setTab(id,id==='execution'?[]:['run'])}/>
    {current==='source'&&<SourceExplorer key={props.snapshot.project.id} {...props} />}
    <div hidden={current !== 'records'}><TestExecutionHistory {...props} active={current === 'records'} /></div>
    <div hidden={current !== 'cases'}><TestCases {...props} active={current === 'cases'} /></div>
    <div hidden={current !== 'acceptance'}><RequirementAcceptance {...props} /></div>
    <div className="test-legacy" hidden={current !== 'execution'}><SuiteTesting {...props} /></div>
  </div>;
}
