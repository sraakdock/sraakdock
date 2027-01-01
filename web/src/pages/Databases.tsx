import { useQuery } from '@tanstack/react-query'
import { useState, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { api, type Databases, type Node } from '../api'
import { Alert, Button, Card, CopyButton, bytes, Field, Icon, Input, Modal, Pill, Select, Status, Terminal, TextArea, useAction } from '../ui'

import Monitor from './app/Monitor'

type Server = Databases['servers'][number]
type Pooler = Databases['poolerDefaults']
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
        refetchInterval: (q) => (q.state.data?.servers.some((s) => !s.ready || (s.pooler && !s.poolerReady) || (s.replica && !s.replica.ready)) ? 3000 : 30000),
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
                                <p className="text-xs opacity-60">{t('Databases')}: {s.databases.length}{s.engine === 'postgres' && ` · ${t('Users')}: ${s.users.length}`}</p>
                            </div>
                        </Link>
                    </li>
                ))}
            </ul>
            {creating && data.data && <CreateServer engine={creating} versions={data.data.versions[creating]} onClose={() => setCreating(null)} />}
        </>
    )
}

const useNodes = () => useQuery({ queryKey: ['nodes'], queryFn: () => api<Node[]>('GET', '/nodes') }).data ?? []
const nodeName = (nodes: Node[], id: string) => nodes.find((n) => n.id === id)?.hostname ?? id.slice(0, 12)

function NodeOptions({ nodes }: { nodes: Node[] }) {
    const { t } = useTranslation()
    return nodes.map((n) => (
        <option key={n.id} value={n.id} disabled={n.state !== 'ready'}>{n.hostname} ({n.address}){n.current ? ` · ${t('main')}` : ''}</option>
    ))
}

function Badges({ server }: { server: Server }) {
    const nodes = useNodes()
    return (
        <div className="flex flex-wrap items-center gap-2">
            {nodes.length > 1 && <span className="badge badge-soft badge-sm gap-1"><Icon name="hard-drives" />{nodeName(nodes, server.nodeId)}</span>}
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
    const data = useDatabases()
    const { t } = useTranslation()
    const navigate = useNavigate()
    const [dialog, setDialog] = useState<Dialog | null>(null)
    const close = () => setDialog(null)
    const path = `/databases/${server.name}`
    // The tab is in the address, so reloading or sharing the link keeps it.
    const [params, setParams] = useSearchParams()
    const monitoring = params.get('tab') === 'monitor'
    const tabs = [
        { id: 'overview', label: t('Databases'), icon: 'database' },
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
            {monitoring ? (<>
                <Monitor path={path} name={server.name} instances={1} />
                {server.replica && <ServiceLogs url={`${path}/replica/logs`} title={t('Replica logs')} name={`replica-${server.name}`} />}
                {server.pooler && <ServiceLogs url={`${path}/pooler/logs`} title={t('PgBouncer logs')} name={`pool-${server.name}`} />}
            </>) : (<>
            {passwords.error && <Alert>{passwords.error.message}</Alert>}
            {server.engine === 'redis' ? (<>
                <RedisDatabases server={server} passwords={passwords.data} onNew={() => setDialog({ kind: 'database' })}
                    onConnect={(database) => setDialog({ kind: 'connect', database })} onDrop={(database) => setDialog({ kind: 'drop', database })} />
                <RedisConnection server={server} password={passwords.data?.default} />
            </>) : (<>
            <ReplicaCard server={server} />
            <PoolerCard server={server} defaults={data.data!.poolerDefaults} />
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

            {dialog?.kind === 'database' && (server.engine === 'redis'
                ? <NewRedisDatabase path={path} onClose={close} />
                : <NewDatabase server={server} onClose={close} />)}
            {dialog?.kind === 'user' && <NewUser path={path} onClose={close} />}
            {dialog?.kind === 'connect' && <Connect server={server} database={dialog.database} onClose={close} />}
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
        <Card icon="plugs-connected" title={t('Default user')}>
            <p className="text-sm opacity-60">{t('Uses database 0, which every database user can also read. Give each app its own database.')}</p>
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
    const nodes = useNodes()
    // Empty means the main server.
    const [nodeId, setNodeId] = useState('')
    const create = useAction(() => api('POST', '/databases', { name, engine, version, nodeId }), onClose)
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
                {nodes.length > 1 && (
                    <Field label={t('Run on')}>
                        <Select value={nodeId || nodes.find((n) => n.current)?.id} onChange={(e) => setNodeId(e.target.value)}><NodeOptions nodes={nodes} /></Select>
                    </Field>
                )}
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

function NewRedisDatabase({ path, onClose }: { path: string; onClose: () => void }) {
    const { t } = useTranslation()
    const [name, setName] = useState('')
    const create = useAction(() => api('POST', `${path}/databases`, { name }), onClose)
    return (
        <Modal icon="database" title={t('New database')} onClose={onClose}>
            <form className="space-y-3" onSubmit={submit(() => create.run())}>
                <Field label={t('Name')} hint={t('Lower case letters, digits and _. A user and password are generated.')}>
                    <Input autoFocus value={name} onChange={(e) => setName(e.target.value)} />
                </Field>
                <Button type="submit" icon="plus" className="w-full" disabled={!name || create.busy}>{t('Create')}</Button>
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

function Connect({ server, database, onClose }: { server: Server; database: string; onClose: () => void }) {
    const { t } = useTranslation()
    const path = `/databases/${server.name}`
    const url = useQuery({
        queryKey: ['database-url', path, database],
        queryFn: () => api<{ url: string }>('GET', `${path}/databases/${database}/url`),
        gcTime: 0,
    })
    const direct = url.data?.url
    const pooled = server.pooler && direct?.replace(`@${server.host}:5432/`, `@${poolerHost(server)}:${poolerPort}/`)
    const replica = server.replica && direct?.replace(`@${server.host}:5432/`, `@${server.replica.host}:5432/`)
    return (
        <Modal icon="plugs-connected" title={`${t('Connect')} ${database}`} onClose={onClose}>
            <p className="text-sm opacity-60">{server.engine === 'redis' ? t('Add this to an app as a secret variable, such as REDIS_URL.') : t('Add this to an app as a secret variable, such as DATABASE_URL.')}</p>
            {url.error && <Alert>{url.error.message}</Alert>}
            {pooled && <URLBox label={t('Through PgBouncer')} url={pooled} />}
            {direct && <URLBox label={pooled || replica ? t('Direct') : ''} url={direct} />}
            {replica && <URLBox label={t('Read-only replica')} url={replica} />}
        </Modal>
    )
}

function URLBox({ label, url }: { label: string; url: string }) {
    const { t } = useTranslation()
    return (
        <div className="space-y-1">
            {label && <span className="text-xs font-medium opacity-80">{label}</span>}
            <div className="flex items-center gap-2 rounded-box border border-base-300 p-2">
                <code className="min-w-0 flex-1 text-xs break-all">{url}</code>
                <CopyButton value={url} label={`${t('Copy')} ${label}`} />
            </div>
        </div>
    )
}

const poolerPort = 6432
const poolerHost = (server: Server) => `pool-${server.name}`

function PoolerCard({ server, defaults }: { server: Server; defaults: Pooler }) {
    const { t } = useTranslation()
    const [editing, setEditing] = useState(false)
    const disable = useAction(() => api('DELETE', `/databases/${server.name}/pooler`))
    const p = server.pooler
    return (
        <Card icon="arrows-merge" title="PgBouncer" actions={p ? <>
            <Button kind="secondary" icon="gear-six" onClick={() => setEditing(true)}>{t('Settings')}</Button>
            <Button kind="ghost" icon="power" disabled={disable.busy} onClick={() => confirm(t('Disable PgBouncer? Apps connecting through it will lose their database.')) && disable.run()}>{t('Disable')}</Button>
        </> : <Button icon="plus" disabled={!server.ready} onClick={() => setEditing(true)}>{t('Enable PgBouncer')}</Button>}>
            {p ? (
                <div className="flex flex-wrap items-center gap-2">
                    <Pill value={server.poolerReady ? 'ready' : 'starting'} />
                    <span className="flex items-center gap-1 font-mono text-xs opacity-70">
                        {poolerHost(server)}:{poolerPort}<CopyButton value={poolerHost(server)} label={`${t('Copy')} ${t('Host')}`} />
                    </span>
                    <span className="text-xs opacity-60">{p.poolMode} · {t('pool size')} {p.defaultPoolSize} · {t('max clients')} {p.maxClientConn}</span>
                </div>
            ) : <p className="text-sm opacity-60">{t('Pools connections for every database and user on this server.')}</p>}
            <Status action={disable} />
            {editing && <PoolerSettings server={server} saved={p ?? defaults} onClose={() => setEditing(false)} />}
        </Card>
    )
}

function PoolerSettings({ server, saved, onClose }: { server: Server; saved: Pooler; onClose: () => void }) {
    const { t } = useTranslation()
    const [form, setForm] = useState(saved)
    const save = useAction(() => api('PUT', `/databases/${server.name}/pooler`, form), onClose)
    const set = (patch: Partial<Pooler>) => setForm({ ...form, ...patch })
    const numbers = [
        ['maxClientConn', t('Max client connections'), 'max_client_conn'],
        ['defaultPoolSize', t('Default pool size'), 'default_pool_size'],
        ['minPoolSize', t('Min pool size'), 'min_pool_size'],
        ['reservePoolSize', t('Reserve pool size'), 'reserve_pool_size'],
        ['maxDbConnections', t('Max database connections (0 = no limit)'), 'max_db_connections'],
    ] as const
    return (
        <Modal icon="arrows-merge" title={server.pooler ? t('PgBouncer settings') : t('Enable PgBouncer')} onClose={onClose}>
            <form className="space-y-3" onSubmit={submit(() => save.run())}>
                <Field label={t('Pool mode')} hint="pool_mode">
                    <Select value={form.poolMode} onChange={(e) => set({ poolMode: e.target.value as Pooler['poolMode'] })}>
                        <option value="transaction">transaction</option>
                        <option value="session">session</option>
                        <option value="statement">statement</option>
                    </Select>
                </Field>
                <div className="grid gap-3 sm:grid-cols-2">
                    {numbers.map(([key, label, name]) => (
                        <Field key={key} label={label} hint={name}>
                            <Input type="number" min={0} value={form[key]} onChange={(e) => set({ [key]: Number(e.target.value) })} />
                        </Field>
                    ))}
                </div>
                <Field label={t('Extra settings')} hint={t('One name = value per line.')}>
                    <TextArea rows={4} placeholder="server_idle_timeout = 600" value={form.extra} onChange={(e) => set({ extra: e.target.value })} />
                </Field>
                <Button type="submit" icon="floppy-disk" className="w-full" disabled={save.busy}>{server.pooler ? t('Save and restart') : t('Enable')}</Button>
                <Status action={save} />
            </form>
        </Modal>
    )
}

function ServiceLogs({ url, title, name }: { url: string; title: string; name: string }) {
    const { t } = useTranslation()
    const logs = useQuery({ queryKey: ['service-logs', url], queryFn: () => api<{ logs: string }>('GET', url), refetchInterval: 4000 })
    return (
        <Card icon="scroll" title={title}>
            {logs.error && <Alert>{logs.error.message}</Alert>}
            <Terminal follow title={`logs ${name}`}>{logs.data?.logs || t('No output.')}</Terminal>
        </Card>
    )
}

function ReplicaCard({ server }: { server: Server }) {
    const { t } = useTranslation()
    const nodes = useNodes()
    const [adding, setAdding] = useState(false)
    const remove = useAction(() => api('DELETE', `/databases/${server.name}/replica`))
    const r = server.replica
    const others = nodes.filter((n) => n.id !== server.nodeId)
    return (
        <Card icon="copy-simple" title={t('Read replica')} actions={r
            ? <Button kind="ghost" icon="trash" disabled={remove.busy} onClick={() => confirm(t('Remove the read replica? Apps reading from it will lose their database.')) && remove.run()}>{t('Remove')}</Button>
            : <Button icon="plus" disabled={!server.ready || others.length === 0} onClick={() => setAdding(true)}>{t('Add replica')}</Button>}>
            {r ? (
                <div className="flex flex-wrap items-center gap-2">
                    <Pill value={r.ready ? 'ready' : 'starting'} />
                    <span className="badge badge-soft badge-sm gap-1"><Icon name="hard-drives" />{nodeName(nodes, r.nodeId)}</span>
                    <span className="flex items-center gap-1 font-mono text-xs opacity-70">
                        {r.host}:{engines.postgres.port}<CopyButton value={r.host} label={`${t('Copy')} ${t('Host')}`} />
                    </span>
                    {r.ready && <span className="text-xs opacity-60">{t('behind by')} {bytes(r.lag)}</span>}
                </div>
            ) : (
                <p className="text-sm opacity-60">
                    {others.length > 0 ? t('A read-only copy on another server that follows this one.') : t('Add a second server on the Cluster page to use a replica.')}
                </p>
            )}
            <Status action={remove} />
            {adding && <AddReplica server={server} nodes={others} onClose={() => setAdding(false)} />}
        </Card>
    )
}

function AddReplica({ server, nodes, onClose }: { server: Server; nodes: Node[]; onClose: () => void }) {
    const { t } = useTranslation()
    const [nodeId, setNodeId] = useState(nodes.find((n) => n.state === 'ready')?.id ?? '')
    const add = useAction(() => api('POST', `/databases/${server.name}/replica`, { nodeId }), onClose)
    return (
        <Modal icon="copy-simple" title={t('Add replica')} onClose={onClose}>
            <form className="space-y-3" onSubmit={submit(() => add.run())}>
                <Field label={t('Run on')}>
                    <Select value={nodeId} onChange={(e) => setNodeId(e.target.value)}><NodeOptions nodes={nodes} /></Select>
                </Field>
                <Button type="submit" icon="plus" className="w-full" disabled={!nodeId || add.busy}>{t('Add replica')}</Button>
                <Status action={add} />
            </form>
        </Modal>
    )
}

function RedisDatabases({ server, passwords, onNew, onConnect, onDrop }: {
    server: Server; passwords?: Record<string, string>; onNew: () => void; onConnect: (d: string) => void; onDrop: (d: string) => void
}) {
    const { t } = useTranslation()
    return (
        <Card icon="database" title={t('Databases')} actions={<Button kind="secondary" icon="plus" disabled={!server.ready} onClick={onNew}>{t('New database')}</Button>}>
            {server.databases.length === 0 ? <p className="text-xs opacity-60">{t('None yet.')}</p> : (
                <div className="overflow-x-auto"><table className="table table-sm">
                    <thead><tr><th>{t('Database')}</th><th>{t('Number')}</th><th>{t('Password')}</th><th /></tr></thead>
                    <tbody>
                        {server.databases.map((d) => (
                            <tr key={d.name}>
                                <td><Copyable value={d.name} label={t('Database')} /></td>
                                <td className="font-mono">{d.number}</td>
                                <td><Password value={passwords?.[d.owner]} user={d.owner} /></td>
                                <td className="text-right">
                                    <Button kind="ghost" icon="plugs-connected" onClick={() => onConnect(d.name)}>{t('Connect')}</Button>
                                    <Button kind="ghost" icon="trash" aria-label={`${t('Delete')} ${d.name}`} disabled={!server.ready} onClick={() => onDrop(d.name)} />
                                </td>
                            </tr>
                        ))}
                    </tbody>
                </table></div>
            )}
        </Card>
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
