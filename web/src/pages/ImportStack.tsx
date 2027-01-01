import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { api, type GitHubRepo, type GitHubStatus, type ImportRequest, type ImportStatus, type StackPreview } from '../api'
import { Alert, Button, Check, Field, Icon, Input, Select, Status, useAction } from '../ui'

/** Creates the apps and databases that a repository's sd.yaml describes. */
export default function ImportStack({ onClose }: { onClose: () => void }) {
    const { t } = useTranslation()
    const github = useQuery({ queryKey: ['github'], queryFn: () => api<GitHubStatus>('GET', '/github') })
    const repos = useQuery({ queryKey: ['github-repos'], queryFn: () => api<GitHubRepo[]>('GET', '/github/repos'), enabled: !!github.data?.connected })
    const [repo, setRepo] = useState('')
    const [branch, setBranch] = useState('')
    const [read, setRead] = useState('')
    const [started, setStarted] = useState('')

    const preview = useQuery({
        queryKey: ['stack', repo, read], enabled: !!repo && !!read, retry: false, staleTime: Infinity,
        queryFn: () => api<StackPreview>('GET', `/stacks/preview?repo=${encodeURIComponent(repo)}&branch=${encodeURIComponent(read)}`),
    })

    if (started) return <Progress id={started} onClose={onClose} />
    if (github.data && !github.data.connected) {
        return <Alert kind="warning">{t('Connect GitHub first, on the')} <Link className="link" to="/system">{t('System page')}</Link>.</Alert>
    }
    return (
        <div className="space-y-3">
            <Field label={t('Repository')}>
                <Select value={repo} onChange={(e) => {
                    const chosen = repos.data?.find((r) => r.fullName === e.target.value)
                    setRepo(e.target.value)
                    setBranch(chosen?.defaultBranch ?? '')
                    setRead(chosen?.defaultBranch ?? '')
                }}>
                    <option value="">{repos.isFetching ? t('Loading...') : t('Choose a repository')}</option>
                    {repos.data?.map((r) => <option key={r.fullName} value={r.fullName}>{r.fullName}</option>)}
                </Select>
            </Field>
            {repos.error && <Alert>{repos.error.message}</Alert>}
            {repo && (
                <Field label={t('Branch')}>
                    <Input value={branch} onChange={(e) => setBranch(e.target.value)} onBlur={() => setRead(branch.trim())}
                        onKeyDown={(e) => { if (e.key === 'Enter') setRead(branch.trim()) }} />
                </Field>
            )}
            {preview.isFetching && <p className="flex items-center gap-2 text-sm"><span className="loading loading-spinner loading-xs" />{t('Reading sd.yaml...')}</p>}
            {preview.error && <Alert>{preview.error.message}</Alert>}
            {preview.data && <Review key={`${repo}@${read}`} repo={repo} branch={read} stack={preview.data} onStarted={setStarted} />}
        </div>
    )
}

function Review({ repo, branch, stack, onStarted }: { repo: string; branch: string; stack: StackPreview; onStarted: (id: string) => void }) {
    const { t } = useTranslation()
    const [prefix, setPrefix] = useState(stack.name)
    // null until chosen, where there is an existing server to choose instead of a new one.
    const [servers, setServers] = useState<Record<string, string | null>>(
        () => Object.fromEntries(stack.databases.map((d) => [d.name, d.existing.length ? null : ''])))
    const [allowed, setAllowed] = useState<Record<string, boolean>>({})
    const [inputs, setInputs] = useState<Record<string, string>>({})
    const [exposed, setExposed] = useState<Record<string, boolean>>({})

    const start = useAction(async () => {
        const body: ImportRequest = {
            repo, branch, prefix, inputs, public: exposed,
            databases: Object.fromEntries(stack.databases.map((d) => [d.name, { server: servers[d.name] ?? '', allowSuperuser: !!allowed[d.name] }])),
        }
        onStarted((await api<ImportStatus>('POST', '/stacks', body)).id)
    })
    const undecided = stack.databases.some((d) => servers[d.name] === null || (d.superuser && servers[d.name] && !allowed[d.name]))

    return (
        <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); start.run() }}>
            <Field label={t('Prefix')} hint={t('Every app and database is named after it.')}>
                <Input value={prefix} onChange={(e) => setPrefix(e.target.value)} />
            </Field>

            <h4 className="text-sm font-bold">{t('Services')} ({stack.services.length})</h4>
            <ul className="divide-y divide-base-300 rounded-box border border-base-300 text-sm">
                {stack.services.map((s) => (
                    <li key={s.name} className="flex items-center gap-2 px-3 py-1.5">
                        <Icon name={s.built ? 'git-branch' : 'package'} className="text-primary" />
                        <span className="truncate font-mono">{prefix}-{s.name}</span>
                        <span className="ml-auto truncate text-xs opacity-60">{s.built ? t('built from the repository') : s.source}</span>
                        {s.public === 'true' && <span className="badge badge-primary badge-xs">{t('public')}</span>}
                    </li>
                ))}
            </ul>
            {stack.services.filter((s) => s.public === 'optional').map((s) => (
                <Check key={s.name} label={t('Give {{name}} a public address', { name: `${prefix}-${s.name}` })}
                    checked={!!exposed[s.name]} onChange={(v) => setExposed({ ...exposed, [s.name]: v })} />
            ))}

            {stack.databases.length > 0 && <h4 className="text-sm font-bold">{t('Databases')}</h4>}
            {stack.databases.map((d) => (
                <div key={d.name} className="space-y-2">
                    <Field label={`${d.name} · ${d.type === 'redis' ? 'Redis' : 'PostgreSQL'} ${d.version}+`}
                        hint={d.roles.length ? t('Logins: {{roles}}', { roles: d.roles.join(', ') }) : undefined}>
                        <Select value={servers[d.name] ?? '?'} onChange={(e) => setServers({ ...servers, [d.name]: e.target.value === '?' ? null : e.target.value })}>
                            {d.existing.length > 0 && <option value="?">{t('Choose where it goes')}</option>}
                            <option value="">{t('A new server ({{name}})', { name: `${prefix}-${d.name}` })}</option>
                            {d.existing.map((name) => <option key={name} value={name}>{t('Existing: {{name}}', { name })}</option>)}
                        </Select>
                    </Field>
                    {d.superuser && !!servers[d.name] && (
                        <Check label={t('Allow a login of this app to read and change every database on {{name}}', { name: servers[d.name] })}
                            checked={!!allowed[d.name]} onChange={(v) => setAllowed({ ...allowed, [d.name]: v })} />
                    )}
                </div>
            ))}

            {stack.inputs.length > 0 && <h4 className="text-sm font-bold">{t('Settings')}</h4>}
            {stack.inputs.map((i) => (
                <Field key={i.name} label={i.required ? `${i.name} *` : i.name}>
                    <Input type={i.secret ? 'password' : 'text'} autoComplete={i.secret ? 'new-password' : 'off'} placeholder={i.default}
                        value={inputs[i.name] ?? ''} onChange={(e) => setInputs({ ...inputs, [i.name]: e.target.value })} />
                </Field>
            ))}
            <p className="text-xs opacity-60">{t('Fields can be left empty. Services missing one marked * are created but not deployed.')}</p>
            <Button type="submit" icon="download-simple" className="w-full" disabled={!prefix || undecided || start.busy}>{t('Import')}</Button>
            <Status action={start} />
        </form>
    )
}

function Progress({ id, onClose }: { id: string; onClose: () => void }) {
    const { t } = useTranslation()
    const client = useQueryClient()
    const status = useQuery({
        queryKey: ['import', id], queryFn: () => api<ImportStatus>('GET', `/stacks/imports/${id}`),
        refetchInterval: (q) => (q.state.data?.done ? false : 1500),
    })
    const s = status.data
    useEffect(() => { if (s?.done) client.invalidateQueries({ queryKey: ['apps'] }) }, [s?.done, client])
    useEffect(() => { if (s?.done) client.invalidateQueries({ queryKey: ['projects'] }) }, [s?.done, client])
    return (
        <div className="space-y-3">
            <pre className="max-h-64 overflow-auto rounded-box bg-base-200 p-3 text-xs whitespace-pre-wrap">{s?.log.join('\n')}</pre>
            {status.error && <Alert>{status.error.message}</Alert>}
            {!s?.done && <p className="flex items-center gap-2 text-sm"><span className="loading loading-spinner loading-xs" />{t('Working...')}</p>}
            {s?.error && <Alert>{s.error}</Alert>}
            {s?.done && !s.error && (
                <>
                    {s.apps.some((a) => a.missing.length > 0)
                        ? <Alert kind="warning">{t('Fill in the empty variables under Configuration, then deploy the apps that were waiting.')}</Alert>
                        : <Alert kind="success">{t('Imported. The apps are being built and deployed.')}</Alert>}
                    <Button className="w-full" icon="check" onClick={onClose}>{t('Done')}</Button>
                </>
            )}
        </div>
    )
}
