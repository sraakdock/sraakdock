import { useQuery } from '@tanstack/react-query'
import { useState, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { api, type Databases } from '../api'
import { Alert, Button, Card, CopyButton, Field, Icon, Input, Modal, Pill, Select, Status, useAction } from '../ui'

import Monitor from './app/Monitor'

type Server = Databases['servers'][number]
type Engine = Server['engine']

const engines: Record<Engine, { label: string; port: number }> = {
    postgres: { label: 'PostgreSQL', port: 5432 },
    redis: { label: 'Redis', port: 6379 },
}

function useDatabases() {
    return useQuery({
        queryKey: ['databases'],
        queryFn: () => api<Databases>('GET', '/databases'),
        // A new server takes a while to start.
        refetchInterval: (q) => (q.state.data?.servers.some((s) => !s.ready) ? 3000 : 30000),
    })
}

export default function DatabasesPage() {
    const { t } = useTranslation()
    const data = useDatabases()
    const [creating, setCreating] = useState<Engine | null>(null)
    const servers = data.data?.servers ?? []
    return (
        <>
            <div className="flex flex-wrap items-center justify-between gap-2">
                <h1 className="text-xl font-bold">{t('Databases')}</h1>
                <div className="dropdown dropdown-end">
                    {/* A div, because Safari does not focus buttons on click. */}
                    <div tabIndex={0} role="button" className="btn btn-sm btn-primary"><Icon name="plus" className="text-base" />{t('Create database')}<Icon name="caret-down" /></div>
                    <ul tabIndex={0} className="dropdown-content menu z-10 mt-1 w-44 rounded-box border border-base-300 bg-base-100 p-1 shadow">
                        {(Object.keys(engines) as Engine[]).map((engine) => (
                            <li key={engine}>
                                <button type="button" onClick={() => { (document.activeElement as HTMLElement | null)?.blur(); setCreating(engine) }}>
                                    <Icon name="database" />{engines[engine].label}
                                </button>
                            </li>
                        ))}
                    </ul>
                </div>
            </div>
            {data.error && <Alert>{data.error.message}</Alert>}
            {data.data && servers.length === 0 && (
                <p className="rounded-box border border-dashed border-base-300 p-6 text-center text-sm opacity-60">{t('No database servers yet.')}</p>
            )}
            <ul className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                {servers.map((s) => (
                    <li key={s.name}>
                        <Link to={`/databases/${s.name}`} className="card card-border h-full border-base-300 bg-base-100 hover:border-primary">
                            <div className="card-body gap-2 p-4">
                                <h2 className="card-title text-sm"><Icon name="database" className="text-lg text-primary" /><span className="truncate font-mono">{s.name}</span></h2>
                                <Badges server={s} />
                                {s.engine === 'postgres' && <p className="text-xs opacity-60">{t('Databases')}: {s.databases.length} · {t('Users')}: {s.users.length}</p>}
                            </div>
                        </Link>
                    </li>
                ))}
            </ul>
            {creating && data.data && <CreateServer engine={creating} versions={data.data.versions[creating]} onClose={() => setCreating(null)} />}
        </>
    )
}

function Badges({ server }: { server: Server }) {
    return (
        <div className="flex flex-wrap items-center gap-2">
            <span className="badge badge-soft badge-primary badge-sm">{engines[server.engine].label} {server.version}</span>
            <Pill value={server.ready ? 'ready' : 'starting'} />
        </div>
    )
}

type Dialog =
    | { kind: 'database' | 'user' | 'delete' }
    | { kind: 'drop' | 'connect'; database: string }

export function DatabaseServerPage() {
    const { t } = useTranslation()
    const { name } = useParams()
    const data = useDatabases()
    const server = data.data?.servers.find((s) => s.name === name)
    if (data.error && !data.data) return <Alert>{data.error.message}</Alert>
    if (!data.data) return <span className="loading loading-spinner" />
    return (
        <>
            <Link to="/databases" className="link flex items-center gap-1 text-sm opacity-70"><Icon name="arrow-left" />{t('Databases')}</Link>
            {server ? <ServerDetails server={server} /> : <Alert>{t('This database server does not exist.')}</Alert>}
        </>
    )
}

function ServerDetails({ server }: { server: Server }) {
    const { t } = useTranslation()
    const navigate = useNavigate()
    const [dialog, setDialog] = useState<Dialog | null>(null)
    const close = () => setDialog(null)
    const path = `/databases/${server.name}`
    // The tab is in the address, so reloading or sharing the link keeps it.
    const [params, setParams] = useSearchParams()
    const monitoring = params.get('tab') === 'monitor'
    const tabs = [
        { id: 'overview', label: server.engine === 'redis' ? t('Connection') : t('Databases'), icon: 'database' },
        { id: 'monitor', label: t('Logs and status'), icon: 'activity' },
    ]
    const dropUser = useAction((user: string) => api('DELETE', `${path}/users/${user}`))
    // Fetched with the page, so that copying works on the first click.
    const passwords = useQuery({
        queryKey: ['database-passwords', server.name],
        queryFn: () => api<Record<string, string>>('GET', `${path}/passwords`),
        gcTime: 0,
    })
    return (
        <>
            <div className="flex flex-wrap items-center justify-between gap-2">
                <h1 className="flex min-w-0 items-center gap-2 text-xl font-bold"><Icon name="database" className="text-primary" /><span className="truncate font-mono">{server.name}</span></h1>
                <Button kind="ghost" icon="trash" onClick={() => setDialog({ kind: 'delete' })}>{t('Delete server')}</Button>
            </div>
            <div className="flex flex-wrap items-center gap-2">
                <Badges server={server} />
                <span className="flex items-center gap-1 font-mono text-xs opacity-70">
                    {server.host}:{engines[server.engine].port}<CopyButton value={server.host} label={`${t('Copy')} ${t('Host')}`} />
                </span>
            </div>

            <div role="tablist" className="tabs tabs-border">
                {tabs.map((tab) => {
                    const active = (tab.id === 'monitor') === monitoring
                    return (
                        <button key={tab.id} type="button" role="tab" aria-selected={active} className={`tab gap-1.5 whitespace-nowrap ${active ? 'tab-active' : ''}`}
                            onClick={() => setParams(tab.id === 'monitor' ? { tab: 'monitor' } : {}, { replace: true })}>
                            <Icon name={tab.icon} className="text-base" />{tab.label}
                        </button>
                    )
                })}
            </div>
            {monitoring ? <Monitor path={path} name={server.name} instances={1} /> : (<>
            {passwords.error && <Alert>{passwords.error.message}</Alert>}
            {server.engine === 'redis' ? <RedisConnection server={server} password={passwords.data?.default} /> : (<>
            <Section icon="database" title={t('Databases')} action={<Button kind="secondary" icon="plus" disabled={!server.ready} onClick={() => setDialog({ kind: 'database' })}>{t('New database')}</Button>}>
                {server.databases.length === 0 ? <p className="text-xs opacity-60">{t('None yet.')}</p> : (
                    <div className="overflow-x-auto"><table className="table table-sm">
                        <thead><tr><th>{t('Database')}</th><th>{t('User name')}</th><th>{t('Password')}</th><th /></tr></thead>
                        <tbody>
                            {server.databases.map((d) => (
                                <tr key={d.name}>
                                    <td><Copyable value={d.name} label={t('Database')} /></td>
                                    <td><Copyable value={d.owner} label={t('User name')} /></td>
                                    <td><Password value={passwords.data?.[d.owner]} user={d.owner} /></td>
                                    <td className="text-right">
                                        <Button kind="ghost" icon="plugs-connected" onClick={() => setDialog({ kind: 'connect', database: d.name })}>{t('Connect')}</Button>
                                        <Button kind="ghost" icon="trash" aria-label={`${t('Delete')} ${d.name}`} disabled={!server.ready} onClick={() => setDialog({ kind: 'drop', database: d.name })} />
                                    </td>
                                </tr>
                            ))}
                        </tbody>
                    </table></div>
                )}
            </Section>

            <Section icon="users" title={t('Users')} action={<Button kind="secondary" icon="user-plus" disabled={!server.ready} onClick={() => setDialog({ kind: 'user' })}>{t('New user')}</Button>}>
                {server.users.length === 0 ? <p className="text-xs opacity-60">{t('None yet.')}</p> : (
                    <div className="overflow-x-auto"><table className="table table-sm">
                        <thead><tr><th>{t('User name')}</th><th>{t('Password')}</th><th /></tr></thead>
                        <tbody>
                            {server.users.map((u) => (
                                <tr key={u}>
                                    <td><Copyable value={u} label={t('User name')} /></td>
                                    <td><Password value={passwords.data?.[u]} user={u} /></td>
                                    <td className="text-right">
                                        <Button kind="ghost" icon="trash" aria-label={`${t('Delete')} ${u}`} disabled={!server.ready || dropUser.busy}
                                            onClick={() => confirm(`${t('Delete this user?')} ${u}`) && dropUser.run(u)} />
                                    </td>
                                </tr>
                            ))}
                        </tbody>
                    </table></div>
                )}
                <Status action={dropUser} />
            </Section>
            </>)}
            </>)}

            {dialog?.kind === 'database' && <NewDatabase server={server} onClose={close} />}
            {dialog?.kind === 'user' && <NewUser path={path} onClose={close} />}
            {dialog?.kind === 'connect' && <Connect path={path} database={dialog.database} onClose={close} />}
            {dialog?.kind === 'drop' && (
                <Confirm title={t('Delete database')} name={dialog.database} warning={t('All its data is deleted. This cannot be undone.')}
                    path={`${path}/databases/${dialog.database}`} onClose={close} />
            )}
            {dialog?.kind === 'delete' && (
                <Confirm title={t('Delete server')} name={server.name} warning={t('All its data is deleted. This cannot be undone.')}
                    path={path} onClose={close} onDone={() => navigate('/databases')} />
            )}
        </>
    )
}

function RedisConnection({ server, password }: { server: Server; password?: string }) {
    const { t } = useTranslation()
    const url = password ? `redis://default:${password}@${server.host}:${engines.redis.port}` : ''
    return (
        <Card icon="plugs-connected" title={t('Connection')}>
            <p className="text-sm opacity-60">{t('Add this to an app as a secret variable, such as REDIS_URL.')}</p>
            <div className="overflow-x-auto"><table className="table table-sm">
                <thead><tr><th>{t('User name')}</th><th>{t('Password')}</th><th>{t('Connection string')}</th></tr></thead>
                <tbody>
                    <tr>
                        <td><Copyable value="default" label={t('User name')} /></td>
                        <td><Password value={password} user="default" /></td>
                        <td><span className="flex items-center gap-1 font-mono">redis://default:••••@{server.host}:{engines.redis.port}<CopyButton value={url} label={`${t('Copy')} ${t('Connection string')}`} /></span></td>
                    </tr>
                </tbody>
            </table></div>
        </Card>
    )
}

function Section({ title, icon, action, children }: { title: string; icon: string; action: ReactNode; children: ReactNode }) {
    return <Card icon={icon} title={title} actions={action}>{children}</Card>
}

function Copyable({ value, label }: { value: string; label: string }) {
    const { t } = useTranslation()
    return (
        <span className="flex items-center gap-1 font-mono">{value}<CopyButton value={value} label={`${t('Copy')} ${label} ${value}`} /></span>
    )
}

function Password({ value, user }: { value?: string; user: string }) {
    const { t } = useTranslation()
    const [shown, setShown] = useState(false)
    const toggle = `${shown ? t('Hide password') : t('Show password')} ${user}`
    return (
        <span className="flex items-center gap-1 font-mono">
            {shown && value ? value : '••••••••'}
            <button type="button" className="btn btn-ghost btn-sm btn-square" aria-label={toggle} title={toggle} aria-pressed={shown} disabled={!value} onClick={() => setShown(!shown)}>
                <Icon name={shown ? 'eye-slash' : 'eye'} className="text-base" />
            </button>
            <CopyButton value={value ?? ''} label={`${t('Copy')} ${t('Password')} ${user}`} />
        </span>
    )
}

function submit(run: () => void) {
    return (e: FormEvent) => {
        e.preventDefault()
        run()
    }
}

function CreateServer({ engine, versions, onClose }: { engine: Engine; versions: string[]; onClose: () => void }) {
    const { t } = useTranslation()
    const [name, setName] = useState('')
    const [version, setVersion] = useState(versions[0])
    const create = useAction(() => api('POST', '/databases', { name, engine, version }), onClose)
    return (
        <Modal icon="database" title={`${t('Create database')}: ${engines[engine].label}`} onClose={onClose}>
            <form className="space-y-3" onSubmit={submit(() => create.run())}>
                <Field label={t('Name')} hint={t('Lower case letters, digits and dashes.')}>
                    <Input autoFocus value={name} onChange={(e) => setName(e.target.value)} />
                </Field>
                <Field label={t('Version')}>
                    <Select value={version} onChange={(e) => setVersion(e.target.value)}>
                        {versions.map((v) => <option key={v}>{v}</option>)}
                    </Select>
                </Field>
                <Button type="submit" icon="plus" className="w-full" disabled={!name || create.busy}>{t('Create')}</Button>
                <Status action={create} />
            </form>
        </Modal>
    )
}

function NewUser({ path, onClose }: { path: string; onClose: () => void }) {
    const { t } = useTranslation()
    const [name, setName] = useState('')
    const create = useAction(() => api('POST', `${path}/users`, { name }), onClose)
    return (
        <Modal icon="user-plus" title={t('New user')} onClose={onClose}>
            <form className="space-y-3" onSubmit={submit(() => create.run())}>
                <Field label={t('Name')} hint={t('Lower case letters, digits and _. A password is generated.')}>
                    <Input autoFocus value={name} onChange={(e) => setName(e.target.value)} />
                </Field>
                <Button type="submit" icon="user-plus" className="w-full" disabled={!name || create.busy}>{t('Create')}</Button>
                <Status action={create} />
            </form>
        </Modal>
    )
}

function NewDatabase({ server, onClose }: { server: Server; onClose: () => void }) {
    const { t } = useTranslation()
    const path = `/databases/${server.name}`
    const [name, setName] = useState('')
    // Empty stands for a new user named like the database.
    const [owner, setOwner] = useState('')
    const create = useAction(async () => {
        if (!owner && !server.users.includes(name)) await api('POST', `${path}/users`, { name })
        await api('POST', `${path}/databases`, { name, owner: owner || name })
    }, onClose)
    return (
        <Modal icon="database" title={t('New database')} onClose={onClose}>
            <form className="space-y-3" onSubmit={submit(() => create.run())}>
                <Field label={t('Name')} hint={t('Lower case letters, digits and _.')}>
                    <Input autoFocus value={name} onChange={(e) => setName(e.target.value)} />
                </Field>
                <Field label={t('Owner')}>
                    <Select value={owner} onChange={(e) => setOwner(e.target.value)}>
                        <option value="">{t('A user with the same name')}</option>
                        {server.users.map((u) => <option key={u}>{u}</option>)}
                    </Select>
                </Field>
                <Button type="submit" icon="plus" className="w-full" disabled={!name || create.busy}>{t('Create')}</Button>
                <Status action={create} />
            </form>
        </Modal>
    )
}

function Connect({ path, database, onClose }: { path: string; database: string; onClose: () => void }) {
    const { t } = useTranslation()
    const url = useQuery({
        queryKey: ['database-url', path, database],
        queryFn: () => api<{ url: string }>('GET', `${path}/databases/${database}/url`),
        gcTime: 0,
    })
    return (
        <Modal icon="plugs-connected" title={`${t('Connect')} ${database}`} onClose={onClose}>
            <p className="text-sm opacity-60">{t('Add this to an app as a secret variable, such as DATABASE_URL.')}</p>
            {url.error && <Alert>{url.error.message}</Alert>}
            {url.data && (
                <div className="flex items-center gap-2 rounded-box border border-base-300 p-2">
                    <code className="min-w-0 flex-1 text-xs break-all">{url.data.url}</code>
                    <CopyButton value={url.data.url} label={t('Copy')} />
                </div>
            )}
        </Modal>
    )
}

function Confirm({ title, name, warning, path, onClose, onDone = onClose }: { title: string; name: string; warning: string; path: string; onClose: () => void; onDone?: () => void }) {
    const { t } = useTranslation()
    const [typed, setTyped] = useState('')
    const remove = useAction(() => api('DELETE', path), onDone)
    return (
        <Modal icon="trash" title={title} onClose={onClose}>
            <form className="space-y-3" onSubmit={submit(() => typed === name && remove.run())}>
                <p className="text-sm opacity-60">{warning} {t('Type the name to confirm.')}</p>
                <Input autoFocus value={typed} onChange={(e) => setTyped(e.target.value)} placeholder={name} />
                <Button type="submit" kind="danger" icon="trash" className="w-full" disabled={typed !== name || remove.busy}>{t('Delete')}</Button>
                <Status action={remove} />
            </form>
        </Modal>
    )
}
