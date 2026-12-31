# Unified local workspace: role and operating acceptance

## Reference decisions

- T3 Code `f5923bdea434ba6f1637f0c27a3c5b6e8722e0bd`,
  `apps/server/src/auth/RpcAuthorization.ts`: each RPC method has an
  explicit server-side required scope, separated from UI navigation.
- Orca ADE `4804877ce9824a3d984670827b549170149ff9d7`,
  `cloud/apps/relay-edge/src/host-relay/control-authorization.ts`:
  reconnection/continuity preserves an existing authenticated identity;
  temporary transport availability is not permission to issue new control.
- Coordica already has independent Owner/admin and Runner listener
  allowlists and a local restricted Runner browser proxy. Retain these
  rather than changing authority to a shared frontend session or a
  client-side role flag. Keep credentials in the backend; role descriptor
  is presentation metadata, not a grant.

## Server-enforced audience matrix

| Surface | Allow | Deny or omit |
|---|---|---|
| Center loopback admin with Owner credential | global project, requirements, tasks, decisions, blocks, documents, nodes/settings, test policy, raw bounded Leader activity/cursor/SSE, updates | node token or no credential cannot read/mutate Owner APIs |
| Center remote Runner listener, including relay | pair once; authenticated node projection, own Run material/receipt, authorized task claim, heartbeat, requirement proposal, existing node-scoped credentials | Owner routes (even with real Owner credential), global export, Leader raw activity/SSE, software install endpoint |
| Local Runner browser proxy on loopback | projected Center data, explicit requirements, local diagnostics and local signed updates | no Owner proxy or arbitrary API forwarding; reject foreign Origin and nonloopback/rebound host; no credentials in browser JSON |
| Former assignee | own historical Run and receipts | current task text/requirements/scope/diagnostic data after reassignment to another node |
| Paired node with no project | identity and local status | submit requirement until real project exists; no synthetic project identifier |
| Legacy P2 client | existing same-node historical Runs/tasks and requirements | no unclaimed task contents even with existing capability negotiation header |
| Leader activity | live bounded Owner stream or restricted chat projection as already authorized | Runner cannot select raw stream by navigation, guessing route, or reusing Owner credentials remotely; transport disconnect does not imply completion |

`workspace_access` is optional in old stored/transport schemas. It must be
issued by the appropriate authenticated server response, with fixed role and
project and, for nodes, exact node ID. Reuse the agreed explicit capability
lists; private node-owned test capabilities default on when a project exists,
remain absent without a project and respect explicit Owner disable. They are
not global test policy management. No Owner APIs are added to the Runner listener.

## Synthetic acceptance command (candidate)

On the exact combined candidate, run:
```sh
go test -race ./internal/httpapi -run 'Test(UnifiedWorkspace|WorkShareClaimOverDirectAndRelay|RunnerStateNegotiates|RunnerDocumentShareHTTP|LeaderActivity|LeaderOriginalProse|UpdateRoutesRequireOwner|PhaseBOwnerRoutes)' -count=1 -v
go test -race ./internal/nodeconsole -run 'Test(Local|RestrictedProxy|UpdateRunnerConsole)' -count=1 -v
```

Use the existing owned-test supervisor in CI; do not lower its process/disk
safety limits. Run the Go suite natively on Windows and separately prove
frontend role navigation and request behavior with the native build.

## Disposable Windows acceptance (no real project or model)

1. Create new temporary Center and Runner data roots and a temporary Git
   repository. Start both instances normally in foreground. Use uniquely
   identified disposable Nodes (same display name is a valuable negative
   control). Keep native sandbox, TLS and update verification enabled.
2. Browser-open Center and both local Runner consoles. Verify same visual
   system (shell/header/navigation), actual role and project/node identity.
   Runner's controls must be scoped to its task and local host; Owner sees
   global project management and Leader activity. Verify local APIs directly;
   hidden controls alone are insufficient.
3. Owner binds a task to Node A. Neither node receives its task contents before
   an actual claim. Node B cannot claim; A receives the task only under its
   existing authorized claim grant and publishes a
   synthetic fixture receipt. Stop, reconnect and cold-open both programs
   using original identities; check original Run/receipt remains and no
   duplicate dispatch. Repeat with the disposable relay transport. Ensure a
   reassignment does not disclose new task material to the former node.
4. With deterministic local fixture Leader, record actual lifecycle event,
   fetch and stream on Owner console, disconnect/reconnect from last cursor,
   verify no fabricated completion and no duplicated event. Runner must not
   read Owner stream even with an Owner token on the remote listener.
5. Verify signed update status/restart only via existing instance-controlled
   synthetic release test or explicit verified candidate; unchanged trusted
   signer/digest, no version spoofing; old pairing identity survives. Never
   change real installed versions or use real GitHub credentials/models in
   this experiment.

Report exact Git commit, OS, actual run IDs and evidence. “UI rendered”,
cross-compilation, a mock model or a synthetic lifecycle event is not a real
multi-machine or production model acceptance.
