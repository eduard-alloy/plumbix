// Repositories: one card per repository, with its token and review guidance
// (WU-040), and the import panel (WU-041) for bringing in another one.
import { useEffect, useState, type FormEvent } from 'react'
import { api, ApiError } from '../api'
import { agoLong, minutesBetween } from '../format'
import type { GitHubReport, Repo } from '../model'
import { useStore } from '../store'
import { repoName } from '../vm/changes'
import { ImportPanel } from './ImportPanel'

function GuidanceEditor({ repo }: { repo: Repo }) {
  const [text, setText] = useState<string | null>(null)
  const [status, setStatus] = useState('')
  useEffect(() => {
    api
      .repoSettings(repo.id)
      .then((s) => setText(s.guidance))
      .catch(() => setText(''))
  }, [repo.id])
  async function save(e: FormEvent) {
    e.preventDefault()
    setStatus('')
    try {
      const s = await api.updateRepoSettings(repo.id, { guidance: text ?? '' })
      setText(s.guidance)
      setStatus('Saved')
    } catch (err) {
      setStatus(err instanceof ApiError ? err.message : String(err))
    }
  }
  return (
    <form className="guidance-editor" onSubmit={(e) => void save(e)}>
      <label className="label" htmlFor={`guidance-${repo.id}`}>
        Guidance for {repoName(repo)}
      </label>
      <textarea id={`guidance-${repo.id}`} value={text ?? ''} onChange={(e) => setText(e.target.value)} rows={4} maxLength={4000} placeholder="What validators should pay attention to in this repository." disabled={text === null} />
      <div className="form-row">
        <button className="secondary small" type="submit" disabled={text === null}>
          Save
        </button>
        <span className="status-text">{status}</span>
      </div>
    </form>
  )
}

const HOST = { github: 'GitHub', azuredevops: 'Azure DevOps', git: 'git' }

function TokenEditor({ repo, onChanged }: { repo: Repo; onChanged: (set: boolean) => void }) {
  const name = repoName(repo)
  const [state, setState] = useState<{ set: boolean; updatedAt?: string } | null>(null)
  const [editing, setEditing] = useState(false)
  const [value, setValue] = useState('')
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const load = async () => {
    try {
      const s = await api.repoSettings(repo.id)
      setState({ set: !!s.token_set, updatedAt: s.token_updated_at })
      onChanged(!!s.token_set)
    } catch {
      setState({ set: false })
    }
  }
  useEffect(() => {
    void load()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [repo.id])
  const act = async (fn: () => Promise<void>) => {
    setBusy(true)
    setResult(null)
    try {
      await fn()
    } catch (err) {
      setResult({ ok: false, text: err instanceof ApiError ? err.message : String(err) })
    } finally {
      setBusy(false)
    }
  }
  async function save(e: FormEvent) {
    e.preventDefault()
    if (!value) return
    await act(async () => {
      await api.setRepoToken(repo.id, value)
      setValue('')
      setEditing(false)
      await load()
    })
  }
  const hostLabel = HOST[repo.host]
  return (
    <div className="token-editor" aria-label={`Token for ${name}`} role="group">
      <div className="token-state">
        {state === null ? '' : state.set ? `Own token${state.updatedAt ? ` · set ${agoLong(minutesBetween(state.updatedAt, new Date()))}` : ''}` : `Uses the ${hostLabel} token from Settings`}
        <span className="dim"> · a fine-grained token covers only the repositories chosen for it; give this one its own if the host token does not cover it.</span>
      </div>
      <div className="form-row">
        {!editing && (
          <button className="secondary small" onClick={() => setEditing(true)} disabled={busy}>
            {state?.set ? 'Replace' : 'Set'}
          </button>
        )}
        <button className="secondary small" onClick={() => void act(async () => setResult(await api.checkRepoToken(repo.id).then((c) => ({ ok: c.ok, text: c.message }))))} disabled={busy}>
          Check
        </button>
        {state?.set && (
          <button className="quiet" onClick={() => void act(async () => { await api.removeRepoToken(repo.id); await load() })} disabled={busy}>
            Remove
          </button>
        )}
        {result && (
          <span className={result.ok ? 'status-text' : 'status-text error'}>{result.text}</span>
        )}
      </div>
      {editing && (
        <form className="edit" onSubmit={(e) => void save(e)}>
          <input type="password" autoComplete="off" aria-label={`Token value for ${name}`} value={value} onChange={(e) => setValue(e.target.value)} placeholder="Paste the token; it is stored on the server and never shown again" autoFocus />
          <button className="primary" type="submit" disabled={busy || !value} style={{ height: 28 }}>
            Save
          </button>
          <button className="quiet" type="button" onClick={() => { setEditing(false); setValue('') }}>
            Cancel
          </button>
        </form>
      )}
    </div>
  )
}

// GitHubPanel is the per-repository side of the GitHub integration (WU-061):
// the two gating switches, saved through the settings endpoint, and a live
// report of what the App's id and key in Settings cannot say on their own:
// is the App installed here, is plumbix/gate required on each protected
// branch, and do pull requests arrive by webhook or by polling. Every line
// leads with a word, never a colour alone.
function GitHubPanel({ repo, onChanged }: { repo: Repo; onChanged: (pullRequests: boolean, merger: Repo['merger']) => void }) {
  const name = repoName(repo)
  const [pullRequests, setPullRequests] = useState(!!repo.pull_requests)
  const [merger, setMerger] = useState<Repo['merger']>(repo.merger ?? 'plumbix')
  const [report, setReport] = useState<GitHubReport | null>(null)
  const [status, setStatus] = useState<{ ok: boolean; text: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const act = async (fn: () => Promise<void>) => {
    setBusy(true)
    setStatus(null)
    try {
      await fn()
    } catch (err) {
      setStatus({ ok: false, text: err instanceof ApiError ? err.message : String(err) })
    } finally {
      setBusy(false)
    }
  }
  // Turning pull requests on or off sends an empty merger, so the server
  // picks the default for the new value (GitHub merges a gated repository,
  // Plumbix the rest); changing the choice sends the choice alone.
  const save = (patch: { pull_requests?: boolean; merger?: Repo['merger'] | '' }) =>
    act(async () => {
      const s = await api.updateRepoSettings(repo.id, patch)
      setPullRequests(!!s.pull_requests)
      setMerger(s.merger ?? 'plumbix')
      onChanged(!!s.pull_requests, s.merger ?? 'plumbix')
      setStatus({ ok: true, text: 'Saved' })
    })
  const check = () => act(async () => setReport(await api.repoGitHub(repo.id)))
  const word = (ok: boolean, yes: string, no: string, unknown?: boolean) => (unknown ? 'Unknown' : ok ? yes : no)
  return (
    <div className="token-editor github-panel" aria-label={`GitHub for ${name}`} role="group">
      <div className="form-row">
        <label className="switch">
          <input type="checkbox" checked={pullRequests} disabled={busy} onChange={(e) => void save({ pull_requests: e.target.checked, merger: '' })} aria-label={`Pull requests gated for ${name}`} />
          Pull requests gated
        </label>
        <label className="switch">
          Merged by
          <select value={merger} disabled={busy || !pullRequests} onChange={(e) => void save({ merger: e.target.value as Repo['merger'] })} aria-label={`Merged by for ${name}`}>
            <option value="github">GitHub</option>
            <option value="plumbix">Plumbix</option>
          </select>
        </label>
        <button className="secondary small" onClick={() => void check()} disabled={busy}>
          Check
        </button>
        {status && <span className={status.ok ? 'status-text' : 'status-text error'}>{status.text}</span>}
      </div>
      <div className="token-state">
        {pullRequests ? `Open pull requests become changes; ${merger === 'github' ? 'GitHub merges them once plumbix/gate is green, and Plumbix records the merge' : 'Plumbix merges them when the gate approves'}.` : 'Pull requests are not watched; changes come through the API.'}
        <span className="dim"> The App id and key are one per host, in Settings; this check reads what is true for this repository.</span>
      </div>
      {report && (
        <ul className="check-lines" aria-label={`GitHub check for ${name}`}>
          <li>
            <strong>{report.app.configured ? word(report.app.installed, 'Installed', 'Not installed') : 'Not configured'}</strong>
            <span>
              {report.app.message}
              {report.app.configured && !report.app.installed && report.app.install_url ? (
                <>
                  {' '}
                  <a href={report.app.install_url} target="_blank" rel="noreferrer">
                    Install the App
                  </a>
                </>
              ) : null}
            </span>
          </li>
          {report.gate.map((g) => (
            <li key={g.branch}>
              <strong>{word(g.required, 'Required', 'Not required', !g.known)}</strong>
              <span>{g.message}</span>
            </li>
          ))}
          <li>
            <strong>{report.intake.mode === 'webhook' ? (report.intake.last_delivery_at ? 'Webhook' : 'Webhook, nothing yet') : report.intake.mode === 'polling' ? 'Polling' : 'No intake'}</strong>
            <span>{report.intake.message}</span>
          </li>
        </ul>
      )}
    </div>
  )
}

// MergeStrategyPicker sets how Plumbix's own merges land on the repository
// (WU-064), in place of the plain "squash merge" text; GitHub's merges of
// pull requests are not affected, which the title says.
function MergeStrategyPicker({ repo }: { repo: Repo }) {
  const [value, setValue] = useState(repo.merge_strategy)
  const [status, setStatus] = useState('')
  // The list refreshes with what another client set meanwhile; the picker follows it.
  useEffect(() => setValue(repo.merge_strategy), [repo.merge_strategy])
  async function save(next: Repo['merge_strategy']) {
    const previous = value
    setValue(next)
    setStatus('')
    try {
      const s = await api.updateRepoSettings(repo.id, { merge_strategy: next })
      setValue(s.merge_strategy ?? next)
    } catch (err) {
      setValue(previous)
      setStatus(err instanceof ApiError ? err.message : String(err))
    }
  }
  return (
    <span className="dim2 strategy">
      <select className="quiet-select" aria-label={`Merge strategy for ${repoName(repo)}`} title="How Plumbix's own merges land; GitHub's merges of pull requests are not affected" value={value} onChange={(e) => void save(e.target.value as Repo['merge_strategy'])}>
        <option value="squash">squash merge</option>
        <option value="merge">merge commit</option>
        <option value="rebase">rebase merge</option>
      </select>
      {status && <span className="status-text error"> {status}</span>}
    </span>
  )
}

// RepoLifecycle holds the card's pause and remove actions (WU-065). Pause
// stops polling and intake with one click; remove asks for the person's
// name, remembered as the approver's, and an inline confirm, and is
// refused by the server while a change is open or running.
function RepoLifecycle({ repo, onChanged }: { repo: Repo; onChanged: () => void }) {
  const name = repoName(repo)
  const [paused, setPaused] = useState(!!repo.paused)
  useEffect(() => setPaused(!!repo.paused), [repo.paused])
  const [confirming, setConfirming] = useState(false)
  const [by, setBy] = useState(() => {
    try {
      return window.localStorage.getItem('plumbix.approver') ?? ''
    } catch {
      return ''
    }
  })
  const [status, setStatus] = useState('')
  const [busy, setBusy] = useState(false)
  const act = async (fn: () => Promise<void>) => {
    setBusy(true)
    setStatus('')
    try {
      await fn()
    } catch (err) {
      setStatus(err instanceof ApiError ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }
  const togglePause = () =>
    act(async () => {
      const s = await api.updateRepoSettings(repo.id, { paused: !paused })
      setPaused(!!s.paused)
      onChanged()
    })
  const remove = () =>
    act(async () => {
      await api.removeRepo(repo.id, by.trim())
      try {
        window.localStorage.setItem('plumbix.approver', by.trim())
      } catch {
        // nothing to remember with
      }
      setConfirming(false)
      onChanged()
    })
  return (
    <>
      <button className="quiet" onClick={() => void togglePause()} disabled={busy}>
        {paused ? 'Resume' : 'Pause'}
      </button>
      <button className="quiet" aria-expanded={confirming} onClick={() => setConfirming(!confirming)} disabled={busy}>
        Remove
      </button>
      {confirming && (
        <form
          className="remove-confirm"
          aria-label={`Remove ${name}`}
          onSubmit={(e) => {
            e.preventDefault()
            void remove()
          }}
        >
          <span>Remove {name}? Its changes stay for the record; it is refused while one is open or running.</span>
          <input type="text" aria-label="Your name" maxLength={100} value={by} onChange={(e) => setBy(e.target.value)} placeholder="Your name, recorded on the removal" />
          <button className="primary small" type="submit" disabled={busy || !by.trim()}>
            Confirm removal
          </button>
          <button className="quiet" type="button" onClick={() => setConfirming(false)}>
            Keep
          </button>
        </form>
      )}
      {status && <span className="status-text error">{status}</span>}
    </>
  )
}

export function ReposPage() {
  const { state, actions } = useStore()
  const [importing, setImporting] = useState(false)
  const changes = Object.values(state.changes)
  const [open, setOpen] = useState<{ id: string; what: 'guidance' | 'token' | 'github' } | null>(null)
  // The gating a panel saved, shown on the card at once (WU-061).
  const [gating, setGating] = useState<Record<string, { pull_requests: boolean; merger: Repo['merger'] }>>({})
  const [ownToken, setOwnToken] = useState<Record<string, boolean>>({})
  // The Token column must be right before any panel is opened.
  const repoIDs = state.repos.map((r) => r.id).join(',')
  useEffect(() => {
    let live = true
    for (const id of repoIDs.split(',').filter(Boolean)) {
      api
        .repoSettings(id)
        .then((s) => live && setOwnToken((m) => (m[id] === !!s.token_set ? m : { ...m, [id]: !!s.token_set })))
        .catch(() => undefined)
    }
    return () => {
      live = false
    }
  }, [repoIDs])
  return (
    <>
      <div className="sticky">
        <div className="page-header">
          <h1>Repositories</h1>
          <span className="count mono">{state.loaded ? state.repos.length : ''}</span>
          <span className="spacer" />
          <button className={importing ? 'secondary small' : 'primary'} aria-expanded={importing} onClick={() => setImporting(!importing)}>
            Import
          </button>
        </div>
      </div>
      {importing && <ImportPanel onImported={actions.reloadAll} />}
      {state.loaded && state.repos.length === 0 && (
        <div className="empty">
          <h2>No repositories yet</h2>
          <p>Import one from a local folder or clone a remote with the Import button, or register it from the terminal:</p>
          <pre>
            <span className="dim">$ </span>plumbix repo add --host github --url https://github.com/you/repo
          </pre>
        </div>
      )}
      {state.loaded && state.repos.length > 0 && (
        <div className="repos">
          <ul className="repo-cards">
            {state.repos.map((r) => {
              const name = repoName(r)
              const count = changes.filter((c) => c.repo_id === r.id).length
              const panel = open?.id === r.id ? open.what : null
              const toggle = (what: 'guidance' | 'token' | 'github') => setOpen(panel === what ? null : { id: r.id, what })
              const gated = gating[r.id] ?? { pull_requests: !!r.pull_requests, merger: r.merger }
              return (
                <li key={r.id} className="repo-card" aria-label={`Repository ${name}`}>
                  <div className="repo-line top">
                    <span className="mono name" title={r.id}>
                      {name}
                    </span>
                    <span className="host-badge">{HOST[r.host]}</span>
                    <span className="dim2">
                      {count} {count === 1 ? 'change' : 'changes'}
                    </span>
                    <MergeStrategyPicker repo={r} />
                    {gated.pull_requests && <span className="host-badge">Pull requests · {gated.merger === 'github' ? 'GitHub' : gated.merger === 'azuredevops' ? 'Azure DevOps' : 'Plumbix'} merges</span>}
                    {r.paused && <span className="host-badge paused">Paused</span>}
                    <span className="spacer" />
                    {r.host !== 'git' && (
                      <button className="quiet" aria-expanded={panel === 'token'} onClick={() => toggle('token')}>
                        Token
                      </button>
                    )}
                    {r.host === 'github' && (
                      <button className="quiet" aria-expanded={panel === 'github'} onClick={() => toggle('github')}>
                        GitHub
                      </button>
                    )}
                    <button className="quiet" aria-expanded={panel === 'guidance'} onClick={() => toggle('guidance')}>
                      Guidance
                    </button>
                    <RepoLifecycle repo={r} onChanged={actions.reloadAll} />
                  </div>
                  <div className="repo-line bottom">
                    <span className="mono url" title={r.url}>
                      {r.url}
                    </span>
                    <span className="mono">Protected: {r.protected_branches.join(', ')}</span>
                    <span>{r.host === 'git' ? 'No token: plain git uses your SSH keys' : ownToken[r.id] ? 'Own token' : 'Host token'}</span>
                  </div>
                  {panel && (
                    <div className="repo-panel">
                      {panel === 'guidance' ? (
                        <GuidanceEditor repo={r} />
                      ) : panel === 'github' ? (
                        <GitHubPanel repo={{ ...r, pull_requests: gated.pull_requests, merger: gated.merger }} onChanged={(pull_requests, merger) => setGating((m) => ({ ...m, [r.id]: { pull_requests, merger } }))} />
                      ) : (
                        <TokenEditor repo={r} onChanged={(set) => setOwnToken((m) => ({ ...m, [r.id]: set }))} />
                      )}
                    </div>
                  )}
                </li>
              )
            })}
          </ul>
          <p className="footnote">
            Import a repository from a local folder or a remote with the Import button above, or with <span className="mono dim2">plumbix repo add</span> in the terminal.
          </p>
        </div>
      )}
    </>
  )
}
