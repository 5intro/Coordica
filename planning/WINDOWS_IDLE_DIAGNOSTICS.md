# Windows: why an online node has no claimable work (P2-18)

Three operations are independent:

- An authorized Runner polls for existing work even if the project's Leader automation is disabled. The durable task approval, exact role/node binding, capability, current authorization, process-stop and capacity rules remain authoritative.
- Leader auto-approval is an optional Owner delegation; it applies to legal current proposals, not every draft. The automatic approval switch cannot create a task or grant a host.
- Continuous planning is separate. The assessment calls the same read-only authorization/trigger conditions used by the planning worker. It checks approved and admitted goal, bound original work share, remaining requirements, predecessor acceptance/stop evidence, authorization freshness, budget and competing work.

Center Agent manager and task detail expose the same current admission-gate assessment with a reason and next step. Runner Overview and Agent manager display the same aggregate for its own node. A task may still require a live Git baseline and final transactional authority validation; a green snapshot is **not** a claim, lease or permission. Last repository failure is displayed until recovery succeeds. A blocked partial delivery is still blocked even if its stored workflow state is ready. Raw state stays in technical details.

Read-only assessments neither generate a task nor rewrite approval, budget, candidate, history or holds. The actual claim and the pre-read Git admission optimization now share task execution model/tool/role, goal, resource/dependency, progress and grant checks. In particular, a first preclaim-only recovery has its live Git baseline resolved before claim; an unauthorized held delivery does not trigger Git fetching. Existing conditional restart recovery remains limited to its original node. Existing audit and claim fences still revalidate current authority and material.

Runner payload only includes aggregate reasons for confirmed local assignment and own current claimed task IDs (no unclaimed task body, foreign identity, requirement or repository evidence). Legacy Runner strict snapshot shape is unchanged unless it explicitly requests diagnostics via the additive X-Coordica-Dispatch-Diagnostics: 1 header. A new Runner attached to an old Center shows unavailable diagnosis rather than claiming zero work. A node whose older telemetry has not yet reported a protocol is also classified as waiting for current evidence rather than ready.

## Verification and limits

Targeted Go tests use isolated temporary SQLite projects and a local bare Git fixture: held partial delivery (stored ready) cannot claim after online Windows role proof; repeated observations produce no Runs; stale presence causes zero eligible; actual fresh same-node claim does not repeat; dependency and budget gates agree; first-preclaim recovery resolves the real local fixture Git head. Owner/Runner privacy and legacy Runner compatibility are tested, alongside existing continuous planning and recovery regressions. Frontend tests cover unapproved planning goal despite auto-approval setting, stale counts and held-task state. Windows-native team-machine operation and actual Store/Agent invocation are not established by these fixtures. Run the ordinary Windows native regression on the exact integrated PR; use isolated project and original test node, verify missing conditions in Center and Runner and grant only the bounded intended planning responsibility.

The separate PR audit workflow, project-wide PR repair automation and broader immutable-acceptance revision changes are outside this patch.
