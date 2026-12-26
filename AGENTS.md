# Scholar Documents engineering workflow

Start with [DOC-A1](docs/DOC-A1-pdf-foundation.md). Read the relevant acceptance cases and the current diff. Check branch, worktree, remote and existing PRs before editing. Preserve unrelated files. One session owns edits to each branch.

## Model budget

| Work | Owner | Limit |
|---|---|---|
| Scope, implementation, debugging and PR | Scholar Documents on GPT-6.1 Terra, medium | One continuing session |
| Small independent check, fixture inventory or documentation | Luna low or Terra low | Optional, one helper at a time |
| Independent judgment on a ready code PR | Manager assigns GPT-6.2 Sol high | One read-only pass per PR |
| Final decision, merge and post-merge verification | Manager | Human escalation for consequential decisions |

Select the model explicitly when launching work. Instructions alone cannot enforce a model quota. No Astra, recursive delegation, competing implementations or automatic model upgrades. If a smaller model is unavailable, continue on Terra. If the independent reviewer is unavailable, report the gap to Manager. Use ordinary tools for deterministic checks. Skip helpers when direct execution is cheaper.

## From task to PR

1. Pick one observable outcome. State its acceptance test, files in scope and stopping point. Reuse the current plan. No new planning document for routine work.
2. Work on a short-lived branch from current main. For behavior changes, demonstrate a failing fixture first. Make the smallest correction, then run targeted checks. After two unsuccessful attempts at the same blocker, send Manager the failure and a concrete question. Avoid repeating full suites or rereading entire histories.
3. Use synthetic or redistributable fixtures with documented provenance. Keep private PDFs, excerpts, rendered pages, user paths, local binaries and credentials outside Git, CI logs and model prompts. Use explicit file staging. Never stage the inherited license or historical notes without Manager clearance.
4. Before requesting review, inspect the staged diff and run formatting, Go tests, vet and the relevant Windows native checks. Run race checks for concurrency changes when supported. Report skipped checks. Add useful reproducible checks to CI. A passing stub cannot qualify native extraction.
5. Push only the feature branch. Open a focused PR with the observed result, failure cases, actual commands and remaining limitations. No direct pushes to main, self-approval, merge, release or paid model API integrations.

## Handoff and decision

Send Manager a short handoff containing PR URL, base and head SHAs, scope, tests, CI link, risks and decision requested. Use the authorized Manager thread when available. Otherwise leave the same handoff in the session's final response for Manager to collect. Never repeatedly poll or launch a reviewer from CI.

Manager verifies the PR head, checks and scope before assigning the single independent review. Give the reviewer only the diff, relevant contract and test evidence. Ask for reproducible findings with severity, file and line, user impact and the smallest test that would catch each defect. Check source identity, visibility, geometry, partial results, privacy and native resource cleanup where applicable. The reviewer returns a merge or changes recommendation without editing or publishing.

Terra fixes confirmed issues on the same branch. Manager reviews the delta and fresh CI at the new head. A stale verdict does not approve new code. Escalate unresolved risk to Manager instead of starting repeated model reviews. Documentation-only changes get a direct Manager review and link checks.

Manager alone authorizes merge after checking the exact head, required checks and unresolved findings. Verify main afterwards and report the merge SHA and any failures. Ask Mouadh before changing product scope, licensing, public visibility or destructive data behavior. Stop at the DOC-A1 review boundary.

## Project planning references

The [PDF foundation decision](docs/IDR-0001-pdf-foundation.md) records the planned Windows-first Go and native PDFium direction and the optional isolated Layout add-on. Only DOC-A1 is currently authorized for implementation. Later milestones are proposals.

Read the relevant functional specification before changing behavior:

- [Product vision and feature inventory](docs/FRD-0001-product-vision.md)
- [Local PDF workflow](docs/FRD-0002-local-pdf-workflow.md)
- [Scientific document structure](docs/FRD-0003-scientific-structure.md)
- [Evidence and researcher verification](docs/FRD-0004-evidence-verification.md)

Historical Python-era planning snapshots are background only and are excluded from the development baseline.
