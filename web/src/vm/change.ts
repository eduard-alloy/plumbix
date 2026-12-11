// The change screen's view model: everything the page shows, computed from
// the change, its runs and its repo. Pure, so it is tested without the DOM.
import type { Change, ChangeState, CriterionStatus, Repo, Run, Severity, Step, ValidatorDecision, ValidatorOutcome } from '../model'
import { prose, type Block } from './prose'
import { ago, agoLong, clock, dateTime, duration, elapsedSeconds, minutesBetween, plural, shortSha } from '../format'
import { latestJudged, latestRun, origin, repoName, type OriginVM } from './changes'

const HOST: Record<Repo['host'], string> = { github: 'GitHub', azuredevops: 'Azure DevOps', git: 'git' }

export type CriterionRowStatus = CriterionStatus | 'pending'

export interface AssessmentVM {
  validator: string
  status: CriterionStatus
  reason: string
  evidence: string[]
  advisory: boolean
}

export interface CriterionVM {
  id: string
  text: string
  check: string
  status: CriterionRowStatus
  reason: string
  by: string
  evidence: string[]
  more: AssessmentVM[]
}

export interface StepVM {
  name: string
  validator: boolean
  /** Recorded, never counted (WU-030). */
  advisory: boolean
  status: Step['status'] | 'queued'
  /** Exit code plus notes: 'exit 1 · allowed · attempt 3'; for a skipped step, why it did not run. */
  exit: string
  dur: string
  hasLog: boolean
  /** The step's duration in milliseconds, for the stage row's longest step (WU-080); 0 while it runs. */
  ms: number
  stage?: string
  /** What a validator decided: approve, fix, reject, or 'none' when it produced no verdict. Absent for normal steps. */
  outcome?: ValidatorDecision | 'none'
  summary?: string
}

/** StageVM is the row above the steps of one stage (WU-080): the longest step's duration, since the steps of a stage run in parallel, and the worst status among them. */
export interface StageVM {
  name: string
  count: number
  dur: string
  status: StepVM['status']
}

/** StageGroupVM is a run of step rows: the steps of one stage under their stage row, or one unstaged step with no row above it. */
export interface StageGroupVM {
  stage?: StageVM
  steps: StepVM[]
}

/** Worst first: a stage with a failed step is failed, one still running is running, and only a stage of nothing but skipped steps is skipped. */
const STATUS_RANK: StepVM['status'][] = ['failed', 'timed_out', 'errored', 'cancelled', 'running', 'queued', 'succeeded', 'skipped']

/** stageGroups walks the steps in run order and gathers each staged step under the stage of its first appearance; an unstaged step is a group of its own (WU-080). */
export function stageGroups(steps: StepVM[]): StageGroupVM[] {
  const groups: StageGroupVM[] = []
  const byStage = new Map<string, StageGroupVM>()
  for (const s of steps) {
    if (!s.stage) {
      groups.push({ steps: [s] })
      continue
    }
    let g = byStage.get(s.stage)
    if (!g) {
      g = { stage: { name: s.stage, count: 0, dur: '', status: 'skipped' }, steps: [] }
      byStage.set(s.stage, g)
      groups.push(g)
    }
    g.steps.push(s)
  }
  for (const g of groups) {
    if (!g.stage) continue
    const rank = (st: StepVM['status']) => { const i = STATUS_RANK.indexOf(st); return i < 0 ? STATUS_RANK.length : i }
    const worst = g.steps.reduce((w, s) => (rank(s.status) < rank(w) ? s.status : w), g.steps[0].status)
    g.stage = { name: g.stage.name, count: g.steps.length, dur: duration(Math.max(...g.steps.map((s) => s.ms)) / 1000), status: worst }
  }
  return groups
}

export interface FindingVM {
  severity: Severity
  message: string
  validator: string
  advisory: boolean
  criterion: string
  loc: string
  file: string
  line: number
}

export interface FindingGroupVM {
  label: string
  severity: Severity
  items: FindingVM[]
}

export interface RiskVM {
  area: string
  message: string
  validator: string
  advisory: boolean
  humanRequired: boolean
}

export interface IterationVM {
  n: number
  index: number
  status: ChangeState | 'running' | 'errored' | 'cancelled'
  headline: string
  head: string
  dur: string
  ago: string
  selected: boolean
}

export interface ChangeView {
  header: {
    repo: string
    host: string
    src: string
    tgt: string
    head: string
    base: string
    iter: string
    by: string
    origin: OriginVM
    submitted: string
    updated: string
  }
  intent: Block[]
  constraints: string[]
  critCount: string
  criteria: CriterionVM[]
  /** Where the criteria came from (WU-066): a set, in words, or the problem with the set the change named. */
  criteriaSet: { id: string; text: string; problem: string } | null
  judged: boolean
  verdict: {
    runId: string
    state: ChangeState
    iterLabel: string
    sentence: string
    counts: string
    reasons: string[]
    stepsLabel: string
    steps: StepVM[]
    /** The same steps under their stage rows (WU-080). */
    groups: StageGroupVM[]
    mergeNote: string
    record: { commit: string; previous: string; strategy: string; mergedBy: string; mergedAt: string } | undefined
  }
  findings: FindingGroupVM[]
  risks: RiskVM[]
  iterations: IterationVM[]
  evidence: { label: string; runId: string; error: string; steps: StepVM[]; groups: StageGroupVM[] }
  actions: { primary: 'merge' | 'validate' | null; close: boolean; approve: boolean; refresh: boolean }
  /** A person's standing approval, for the verdict panel. */
  /** who is the lead-in sentence: "Approved by Eduard", "Approved on GitHub by lead", or "Approved by a person" for older records. */
  humanApproval: { who: string; reason: string; ago: string } | null
  diffRange: string
  /** Short sha of commits on the branch newer than the judged head, or null. */
  newerCommits: string | null
  /** True when only a person moves the change on: a push starts nothing. */
  needsPerson: boolean
}

function checkLabel(c: Change['acceptance_criteria'][number]): string {
  if (c.check?.steps?.length) return `check: step ${c.check.steps.join(', ')}`
  if (c.check?.command) return `check: ${c.check.command}`
  return c.note ? `no check · ${c.note}` : 'no check'
}

/** exitNote is the exit code with what else the run recorded about the step. */
function exitNote(s: Step): string {
  if (s.status === 'skipped') return s.reason === 'paths' ? 'paths unchanged' : 'not run'
  const parts = [`exit ${s.exit_code}`]
  if (s.allowed_failure) parts.push('allowed')
  if (s.attempts && s.attempts > 1) parts.push(`attempt ${s.attempts}`)
  return parts.join(' · ')
}

/** stepVM is one step row; a running step (WU-027) has no exit or duration yet. */
export function stepVM(s: Step, outcomes?: ValidatorOutcome[]): StepVM {
  const live = s.status === 'running'
  const vm: StepVM = { name: s.name, validator: s.validator, advisory: !!s.advisory, status: s.status, exit: live ? '' : exitNote(s), dur: live ? '' : duration(s.duration_ms / 1000), hasLog: s.status !== 'skipped', ms: live ? 0 : s.duration_ms }
  if (s.stage) vm.stage = s.stage
  if (s.validator && outcomes) {
    const o = outcomes.find((x) => x.name === s.name)
    if (o) {
      vm.outcome = o.outcome ?? 'none'
      vm.summary = o.summary ?? o.error
    }
  }
  return vm
}

function runDuration(r: Run, now: Date): string {
  if (r.status === 'running') return duration(elapsedSeconds(r.started_at, now))
  if (r.finished_at) return duration(Math.max(0, (Date.parse(r.finished_at) - Date.parse(r.started_at)) / 1000))
  return duration(r.steps.reduce((a, s) => a + s.duration_ms, 0) / 1000)
}

function headline(r: Run): string {
  if (r.status === 'running') return 'Running'
  if (r.status === 'cancelled') return 'Cancelled'
  if (r.error) return r.error
  const res = r.result
  if (!res) return r.status === 'errored' ? 'Errored' : 'Finished'
  const blocker = res.findings.find((f) => f.severity === 'blocker')
  switch (res.state) {
    case 'approved':
      return 'All criteria met'
    case 'fix_requested':
      return blocker?.message ?? 'Fixes requested'
    default:
      return res.reasons[0] ?? blocker?.message ?? res.state.replace('_', ' ')
  }
}

export function changeView(c: Change, runs: Run[], repo: Repo | undefined, selected: number | undefined, now: Date): ChangeView {
  const nR = runs.length
  const cur = latestRun(runs)
  const judgedRun = latestJudged(runs)
  const result = judgedRun?.result
  const sel = Math.min(selected ?? nR - 1, nR - 1)
  const run = sel >= 0 ? runs[sel] : undefined
  const judged = !['running', 'open'].includes(c.state)
  const withHead = [...runs].reverse().find((r) => r.head)

  const criteria: CriterionVM[] = c.acceptance_criteria.map((ac) => {
    const combined = result?.criteria.find((x) => x.id === ac.id)
    const check = checkLabel(ac)
    if (!combined) {
      let status: CriterionRowStatus = 'pending'
      let reason = check === 'no check' ? 'Judged when the pipeline finishes' : `Waiting for ${check.replace('check: ', '')}`
      if (judged) {
        status = 'unknown'
        reason = `Not judged: ${cur?.error ?? result?.reasons[0] ?? 'the pipeline produced no verdict'}`
      }
      return { id: ac.id, text: ac.text, check, status, reason, by: '', evidence: [], more: [] }
    }
    // The headline is the first counting assessment; advisory ones follow under "more".
    const headIndex = combined.assessments.findIndex((a) => !a.advisory)
    const head = headIndex >= 0 ? combined.assessments[headIndex] : undefined
    const rest = combined.assessments.filter((_, i) => i !== headIndex)
    return {
      id: ac.id,
      text: ac.text,
      check,
      status: combined.status,
      reason: head?.reason ?? 'Not judged',
      by: head?.validator ?? '',
      evidence: head?.evidence ?? [],
      more: rest.map((a) => ({ validator: a.validator, status: a.status, reason: a.reason, evidence: a.evidence ?? [], advisory: !!a.advisory })),
    }
  })
  const criteriaSet = c.criteria_set
    ? c.criteria_set.problem
      ? { id: c.criteria_set.id, text: `set ${c.criteria_set.id} not used`, problem: c.criteria_set.problem }
      : { id: c.criteria_set.id, text: `from set ${c.criteria_set.id} · ${c.criteria_set.task ?? ''} · ${c.criteria_set.owner ?? ''}`, problem: '' }
    : null
  const met = criteria.filter((x) => x.status === 'met').length
  const tot = criteria.length
  const findingsAll = result?.findings ?? []
  // Counts cover what counted: advisory findings and risks are shown, tagged, but not summed (WU-030).
  const counting = findingsAll.filter((f) => !f.advisory)
  const blockers = counting.filter((f) => f.severity === 'blocker').length
  const risksAll = result?.risks ?? []
  const countingRisks = risksAll.filter((r) => !r.advisory)

  const sentences: Record<ChangeState, string> = {
    approved: `All ${tot} criteria met. No blockers.`,
    fix_requested: `${plural(blockers, 'blocker')}. Sent back to ${c.submitted_by || 'the author'}; a new push validates again.`,
    running: `Validating iteration ${cur?.iteration ?? 1}. The verdict arrives when the pipeline finishes.`,
    needs_human: 'A person must look: the pipeline could not produce evidence.',
    escalated: 'Still not approved after three fix rounds. Push a fix yourself, or close the change.',
    rejected: 'Wrong at the root. Fixing details will not get this approved.',
    merged: `Merged into ${c.target_branch}.`,
    open: nR ? 'Waiting to validate again.' : 'Waiting to validate.',
    closed: 'Closed without merging.',
  }
  const showPipeline = c.state === 'running'
  const verdictSteps = (cur ? (showPipeline ? cur.steps : cur.steps.filter((s) => s.validator)) : []).map((s) => stepVM(s, cur?.result?.validators))
  const evidenceSteps = run ? run.steps.map((s) => stepVM(s, run.result?.validators)) : []
  const strategy = repo?.merge_strategy ?? 'squash'
  const mergeVerb = { squash: 'Merge squashes ', merge: 'Merge creates a merge commit for ', rebase: 'Merge rebases ' }[strategy]
  const reasons = result?.reasons.length ? result.reasons : cur?.error ? [cur.error] : []

  const groups: FindingGroupVM[] = (['blocker', 'major', 'minor'] as Severity[])
    .map((sev) => ({
      severity: sev,
      label: { blocker: 'Blockers', major: 'Major', minor: 'Minor' }[sev],
      items: findingsAll
        .filter((f) => f.severity === sev)
        .map((f) => ({ severity: sev, message: f.message, validator: f.validator, advisory: !!f.advisory, criterion: f.criterion ?? '', loc: f.file ? `${f.file}:${f.line ?? ''}` : '', file: f.file ?? '', line: f.line ?? 0 })),
    }))
    .filter((g) => g.items.length)

  return {
    header: {
      repo: repoName(repo, c.repo_id),
      host: repo ? HOST[repo.host] : '',
      src: c.source_branch,
      tgt: c.target_branch,
      head: withHead ? shortSha(withHead.head) : '—',
      base: withHead ? shortSha(withHead.base) : '—',
      iter: nR ? `${nR} of ${nR}` : '—',
      by: c.submitted_by ?? '',
      origin: origin(c),
      submitted: clock(c.created_at),
      updated: c.state === 'running' ? 'Live' : `Updated ${agoLong(minutesBetween(c.updated_at, now))}`,
    },
    intent: prose(c.intent),
    constraints: c.constraints ?? [],
    critCount: judged ? `${met} of ${tot} met` : `${tot} pending`,
    criteria,
    criteriaSet,
    judged,
    verdict: {
      runId: cur?.id ?? 'no run yet',
      state: c.state,
      iterLabel: cur?.iteration ? `iteration ${cur.iteration}` : '',
      sentence: sentences[c.state],
      counts: judged && result && c.state !== 'needs_human' ? `${met}/${tot} met · ${plural(blockers, 'blocker')} · ${plural(counting.length, 'finding')} · ${plural(countingRisks.length, 'risk')}` : '',
      reasons: ['rejected', 'needs_human', 'escalated'].includes(c.state) ? reasons : [],
      stepsLabel: showPipeline ? 'Pipeline' : 'Validators',
      steps: verdictSteps,
      groups: stageGroups(verdictSteps),
      mergeNote: c.state === 'approved' && cur ? `${mergeVerb}${shortSha(cur.head)} onto ${c.target_branch} (${strategy}, set per repository).` : '',
      record: c.state === 'merged' && c.merge ? { commit: c.merge.commit.slice(0, 12), previous: c.merge.previous.slice(0, 12), strategy: c.merge.strategy, mergedBy: mergedBy(c.merge), mergedAt: dateTime(c.merge.merged_at) } : undefined,
    },
    findings: groups,
    risks: risksAll.map((r) => ({ area: r.area, message: r.message, validator: r.validator, advisory: !!r.advisory, humanRequired: r.human_required })),
    iterations: [...runs]
      .map((r, i) => ({ r, i }))
      .reverse()
      .map(({ r, i }) => ({
        n: r.iteration ?? i + 1,
        index: i,
        status: r.status === 'running' ? 'running' : r.status === 'errored' ? 'errored' : r.status === 'cancelled' ? 'cancelled' : (r.outcome ?? 'open'),
        headline: headline(r),
        head: shortSha(r.head) || '—',
        dur: runDuration(r, now),
        ago: ago(minutesBetween(r.finished_at ?? r.started_at, now)),
        selected: i === sel,
      })),
    evidence: {
      label: run ? `iteration ${run.iteration ?? sel + 1} · ${run.id} · ${shortSha(run.head) || '—'}` : 'none yet',
      runId: run?.id ?? '',
      error: run?.error ?? '',
      steps: evidenceSteps,
      groups: stageGroups(evidenceSteps),
    },
    actions: {
      primary: c.state === 'approved' ? 'merge' : c.state === 'needs_human' || c.state === 'escalated' ? 'validate' : null,
      close: !['merged', 'closed'].includes(c.state),
      approve: c.state === 'needs_human' || c.state === 'escalated',
      refresh: !!c.plumbix_branch && !['merged', 'closed', 'running'].includes(c.state),
    },
    humanApproval: c.human_approval ? { who: approvedBy(c.human_approval), reason: c.human_approval.reason, ago: ago(minutesBetween(c.human_approval.at, now)) } : null,
    diffRange: withHead ? `${shortSha(withHead.base)}..${shortSha(withHead.head)}` : '',
    newerCommits: c.source_head && cur?.head && c.source_head !== cur.head && !['running', 'open', 'merged', 'closed'].includes(c.state) ? shortSha(c.source_head) : null,
    needsPerson: ['needs_human', 'escalated', 'rejected'].includes(c.state),
  }
}

export interface NoticeVM {
  title: string
  body: string
  cmd: string
  action: 'validate' | 'copy' | 'merge' | 'iterations' | 'settings' | 'refresh' | null
  actionLabel: string
}

/** NoticeCtx names the branches and commits a notice talks about; plumbixBranch
 * says Plumbix created the source branch and can update it itself. */
export interface NoticeCtx {
  src: string
  tgt: string
  head: string
  base: string
  plumbixBranch?: boolean
}

/** refusalNotice turns a merge refusal code (or 'validating') into the
 * design's next-step notice. */
export function refusalNotice(code: string, ctx: NoticeCtx): NoticeVM {
  switch (code) {
    case 'source_moved':
      return { title: `Not merged: new commits on ${ctx.src}`, body: `The verdict is for ${ctx.head}. The branch has moved since. Validate again; merge becomes available if the new head is approved.`, cmd: '', action: 'validate', actionLabel: 'Validate again' }
    case 'target_moved':
      if (ctx.plumbixBranch) {
        return {
          title: `Not merged: ${ctx.tgt} moved`,
          body: `${ctx.tgt} moved since the verdict, which was for base ${ctx.base}. Plumbix can bring ${ctx.tgt} into ${ctx.src} and validate the result; a standing approval is given again afterwards.`,
          cmd: '',
          action: 'refresh',
          actionLabel: `Update from ${ctx.tgt}`,
        }
      }
      return {
        title: `Not merged: ${ctx.tgt} moved`,
        body: `${ctx.tgt} moved since the verdict, which was for base ${ctx.base}. Bring ${ctx.tgt} into the branch and push. Plumbix validates the new head.`,
        cmd: `git fetch origin && git merge origin/${ctx.tgt} && git push`,
        action: 'copy',
        actionLabel: 'Copy command',
      }
    case 'push_rejected':
      return { title: 'Not merged: the remote changed during the merge', body: 'Nothing was pushed and the verdict still stands. Try the merge again.', cmd: '', action: 'merge', actionLabel: 'Merge again' }
    case 'push_denied':
      return {
        title: 'Not merged: the host refused the push',
        body: `The host did not accept Plumbix's token for a push to ${ctx.tgt}, or there is none for this repository. Set a token with push rights for the repository in Settings, then merge again. Nothing was pushed and the verdict still stands.`,
        cmd: '',
        action: 'settings',
        actionLabel: 'Open repository settings',
      }
    case 'invalid_state':
      return { title: 'Not merged: this change is no longer approved', body: 'A new push started another validation. Merge becomes available again if it is approved.', cmd: '', action: 'iterations', actionLabel: 'Show iterations' }
    case 'validating':
      return { title: 'Validating again', body: `Plumbix is validating ${ctx.src} again. This page updates as steps finish.`, cmd: '', action: null, actionLabel: '' }
    default:
      return { title: 'Not merged', body: 'The server refused the merge. Reload the change and try again.', cmd: '', action: null, actionLabel: '' }
  }
}

/** refreshNotice turns the outcome of Update from main ('refreshing' for
 * success, or the server's refusal code) into a notice. message is the
 * server's text, used where it names paths or commits. */
export function refreshNotice(code: string, ctx: NoticeCtx, message = ''): NoticeVM {
  const none = { cmd: '', action: null, actionLabel: '' } as const
  switch (code) {
    case 'refreshing':
      return { title: `Updating from ${ctx.tgt}`, body: `Plumbix merged ${ctx.tgt} into ${ctx.src} and is validating the result. This page updates as steps finish.`, ...none }
    case 'already_current':
      return { title: `Already up to date with ${ctx.tgt}`, body: `${ctx.src} contains everything on ${ctx.tgt}. Nothing was pushed.`, ...none }
    case 'merge_conflict':
      return { title: `Not updated: ${ctx.tgt} conflicts with ${ctx.src}`, body: `Both changed the same lines. Nothing was pushed. ${message}`, ...none }
    case 'not_plumbix_branch':
      return { title: 'Not updated: this branch is not Plumbix’s', body: `Plumbix only updates branches it created and nobody else has pushed to. ${message}`, ...none }
    case 'push_denied':
      return { title: 'Not updated: the host refused the push', body: `The host did not accept Plumbix's token for a push to ${ctx.src}, or there is none for this repository. Set a token with push rights for the repository in Settings, then try again. Nothing was pushed.`, cmd: '', action: 'settings', actionLabel: 'Open repository settings' }
    case 'push_rejected':
      return { title: `Not updated: ${ctx.src} moved during the update`, body: 'Nothing was pushed. Reload the change and try again.', ...none }
    case 'invalid_state':
      return { title: 'Not updated: the change moved on', body: 'The change is running, merged or closed. Reload the page to see where it stands.', ...none }
    case 'failed':
      return { title: 'Not updated: Plumbix did not answer', body: `The request did not reach the server or no answer came back. Nothing is known about the branch; reload the change to see whether ${ctx.src} moved.`, ...none }
    default:
      return { title: 'Not updated', body: message || 'The server refused the update. Reload the change and try again.', ...none }
  }
}

/** approvedBy words who approved and through what (WU-060). */
function approvedBy(a: NonNullable<Change['human_approval']>): string {
  if (!a.by) return 'Approved by a person'
  return a.source === 'github_review' ? `Approved on GitHub by ${a.by}` : `Approved by ${a.by}`
}

/** mergedBy words who landed the change: Plumbix, a person on the host, or the host's automatic merge on a requester's behalf (WU-063); the host is GitHub or, since WU-085, Azure DevOps. */
function mergedBy(m: NonNullable<Change['merge']>): string {
  if (m.strategy !== 'github' && m.strategy !== 'azuredevops') return 'Plumbix'
  const host = m.strategy === 'azuredevops' ? 'Azure DevOps' : 'GitHub'
  if (m.auto_merge) return `${host} ${m.strategy === 'azuredevops' ? 'auto-complete' : 'auto-merge'}, requested by ${m.merged_by ?? 'unknown'}`
  return m.merged_by ? `${host}, by ${m.merged_by}` : host
}
