# PentAGI backend audit findings

> Scope note: the supplied scratch directory contained no `backend/` tree or Go files. These references were checked against the public `vxcontrol/pentagi` `main` source fetched on 2026-12-30; line numbers can differ from the user's fork/revision. I could not inspect every provider file, auth sibling, or tools registry from the absent checkout. Confirm against the target commit before filing.

## Ranked findings

1. **Repeated subtask dispatch has no durable progress guard (critical loop class).** `backend/pkg/controller/task.go: Run` (queue-pop/run/refine loop; public source currently compressed as one line) and `backend/pkg/controller/subtasks.go: GenerateSubtasks/RefineSubtasks` (locate exact line in target revision) can keep producing equivalent work after a limited agent fails at the iteration cap. `performAgentChain` in `backend/pkg/providers/performer.go:103-114` returns `ErrAgentModelCall` at the cap; callers can mark the subtask failed, while planning/refinement can emit the same objective again. Raising `maxLimitedAgentChainIterations` only delays the cycle. **Fix:** persist a normalized objective fingerprint and attempt count at task scope; when a failed/replanned subtask matches an existing fingerprint without new evidence, stop automatic dispatch and mark task blocked/failed with a user-visible reason. See structural proposal below.

2. **Iteration exhaustion is categorized as a model-call error and may trigger recovery/replanning.** `backend/pkg/providers/performer.go:109-114` wraps the hard cap in `ErrAgentModelCall`, even though the model may be healthy and the agent may have made no useful progress. **Fix:** introduce a distinct `ErrAgentIterationLimit` carrying iteration count and last-progress metadata. Make task/subtask orchestration handle it as a terminal or escalation state, not a transient model failure eligible for replanning.

3. **The grace-period reflector is invoked without preserving a usable plan when the cap is near.** `backend/pkg/providers/performer.go:115-127` synthesizes a plain-text `result` instead of making a model call, then sends it through the reflector path at `:151-164`. At the same time, the counter is near exhaustion and any reflector-produced tool call is still executed. This can spend remaining calls on shutdown behavior or terminate a useful chain without recording a structured incomplete result. **Fix:** reserve a bounded shutdown budget outside the normal iteration counter; give the reflector the actual progress summary, require a barrier/report result, and return a typed incomplete status if it cannot terminate cleanly.

4. **Tool-call batches execute sequentially with no per-call cancellation checkpoint.** `backend/pkg/providers/performer.go:204-249` iterates all returned calls and invokes `execToolCall`; only after the entire batch does it check `wantToStop` (`:251-253`). A barrier in a multi-call batch therefore does not prevent subsequent calls in that same response. **Fix:** validate the batch first, execute calls in order, and stop immediately on barrier, cancellation, or terminal error; reject or ignore calls after the first barrier. Add explicit timeout budgets for individual tool calls where the executor does not already provide them.

5. **OAuth signing-key initialization errors are logged and ignored.** `backend/pkg/server/services/auth.go:76-85` returns an `AuthService` even when `randBytes(32)` fails, leaving `key` empty; the same key signs/verifies OAuth state (`:280-285`, `:641-649`). This converts a startup entropy failure into a running auth service with a predictable zero-length HMAC key. **Fix:** make `NewAuthService` return `(*AuthService, error)` and fail startup if secure key generation fails; validate key length before serving requests. Also remove the unused local-user count query at `:70-74` if it is not intended to gate initialization.

6. **Summarization failures are swallowed without a circuit breaker.** `backend/pkg/providers/performer.go:254-275` logs summarizer errors and continues with the unchanged chain. If the chain exceeds model context, subsequent calls can fail repeatedly while spending retry/reflector budget. **Fix:** track consecutive compaction failures and estimated/request-reported context size; after a small threshold, return a typed context-capacity error or apply a deterministic truncation fallback rather than retrying the unchanged prompt.

## Root cause and structural fix for stalls/recon loops

The loop crosses two layers with separate counters: `performAgentChain` limits model/tool turns (currently 20 for limited agents; `backend/pkg/providers/performer.go:34-35, 93-114`), while task orchestration repeatedly pops and refines subtasks (`backend/pkg/controller/task.go:Run`). The cap says only “this chain used too many turns”; it does not say whether the subtask advanced, and the planner has no memory that the same semantic objective just failed. Reflector termination therefore closes one chain, but downstream planning can recreate the same work. Large corpus rereads amplify the problem: every restart pays retrieval and context costs again without a new evidence checkpoint.

**Change these functions:**

- `flowProvider.performAgentChain` (`backend/pkg/providers/performer.go`): record progress after successful tool results and meaningful evidence changes; return `ErrAgentIterationLimit` plus compact progress metadata, not a generic model failure.
- `taskWorker.Run` and subtask generation/refinement (`backend/pkg/controller/task.go`, `backend/pkg/controller/subtasks.go`): check a task-scoped repeated-objective guard before dispatching a newly generated subtask.
- The planner/refiner (`GenerateSubtasks` / `RefineSubtasks`): receive a structured failure outcome and exclude exhausted objective fingerprints from automatic plans.

Pseudocode:

```text
fingerprint = normalize(subtask.title + subtask.description)
state = taskProgress[fingerprint] // persisted across worker reloads

before dispatch:
    if state.terminal or state.noProgressAttempts >= MAX_IDENTICAL_ATTEMPTS:
        mark subtask blocked("same objective repeated without progress")
        stop task or request user direction
    state.attempts++
    save(state)

run subtask
if result has new evidence / a changed completion predicate:
    state.noProgressAttempts = 0
    state.evidenceDigest = digest(new evidence)
else if result is iteration-limit / failure:
    state.noProgressAttempts++
    save(state)
    if state.noProgressAttempts >= MAX_IDENTICAL_ATTEMPTS:
        mark objective terminal and do not enqueue an equivalent subtask
    else:
        ask planner for a materially different approach, passing the failure and evidence digest
```

Use a stable normalized hash (case/whitespace normalization plus canonical tool-independent objective text), persist it in the database with attempt count, terminal reason, and evidence digest, and scope it to a task. Do not count a mere new chain ID or repeated corpus retrieval as progress. Keep the threshold small (for example, two no-progress attempts) and expose an explicit “blocked: repeated objective” status to the UI/logs.

## Proposed upstream GitHub issues

### 1. Stop replanning identical subtasks after agent iteration exhaustion

**Body:** Limited agents can hit their per-chain iteration limit while repeatedly reading the same corpus. The reflector then terminates that chain, but task planning can dispatch an equivalent subtask again, producing an unbounded recon loop. Please add a task-scoped, persisted no-progress guard keyed by a normalized subtask objective and evidence digest. After a small number of identical failures without new evidence, mark the objective blocked and surface the reason to the user instead of re-enqueueing it. Include regression coverage for a limited agent that reaches the cap and is repeatedly proposed the same subtask.

### 2. Distinguish iteration-limit failures from provider/model failures

**Body:** `performAgentChain` currently reports iteration exhaustion through the model-call error path. This conflates a healthy model reaching a work budget with transport/provider failures and may allow recovery logic to retry or replan the task. Please add a typed iteration-limit outcome with the last progress/evidence summary and update task/subtask orchestration to stop, escalate, or request a genuinely different plan.

### 3. Make reflector shutdown preserve progress and terminate predictably

**Body:** Near the agent-chain limit, the performer injects a synthetic plain-text response and asks the reflector to finish the chain while sharing the same remaining call budget. This can consume the final calls without a durable incomplete result. Please reserve a small shutdown budget, pass the reflector a structured summary of completed work and remaining objective, and require a terminal barrier/report outcome. If shutdown fails, persist an explicit incomplete status and summary.

### 4. Fail startup when OAuth state signing key generation fails

**Body:** `NewAuthService` logs `randBytes(32)` failure and still returns a service with an empty HMAC key, even though the key signs OAuth state used by callback validation. Please propagate key generation failure from the constructor and prevent the server from starting auth routes unless a full-length cryptographic key is available. Add a test that injects entropy failure and asserts initialization fails closed.
