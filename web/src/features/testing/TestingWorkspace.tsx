import { useRouteField } from '../../hooks/useRouteField';
import { Testing as SuiteTesting } from '../Testing';
import type { TestingProps } from '../Testing';
import { TestCases } from './TestCases';
import { RequirementAcceptance } from './RequirementAcceptance';
import './catalog.css';
import { TestWorkspaceTabs } from './TestWorkspaceTabs';
import { TestExecutionHistory } from './TestExecutionHistory';

export function Testing(props: TestingProps) {
  const [run] = useRouteField('testing', 'run');
  const [tab, setTab] = useRouteField('testing', 'section', 'cases');
  const current = run ? 'execution' : tab;
  if (!props.snapshot.project) return <SuiteTesting {...props} />;
  return <div className="testing-center test-workspace">
    <header className="testing-heading"><h1>测试中心</h1></header>
    <TestWorkspaceTabs tabs={([['records','执行记录'],['cases','测试条目'],['acceptance','需求验收与补测'],['execution','套件与执行']] as const)}
      selected={current} onChange={id=>setTab(id,id==='execution'?[]:['run'])}/>
    <div hidden={current !== 'records'}><TestExecutionHistory {...props} active={current === 'records'} /></div>
    <div hidden={current !== 'cases'}><TestCases {...props} active={current === 'cases'} /></div>
    <div hidden={current !== 'acceptance'}><RequirementAcceptance {...props} /></div>
    <div className="test-legacy" hidden={current !== 'execution'}><SuiteTesting {...props} /></div>
  </div>;
}
