import { useQuery } from '@tanstack/react-query'
import { useState, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type Databases } from '../api'
import { Alert, Button, Card, CopyButton, Field, Icon, Input, Modal, Pill, Select, Status, useAction } from '../ui'

type Server = Databases['servers'][number]

export default function DatabasesPage() {
    const { t } = useTranslation()
    const data = useQuery({
        queryKey: ['databases'],
        queryFn: () => api<Databases>('GET', '/databases'),
        // A new server takes a while to start.
        refetchInterval: (q) => (q.state.data?.servers.some((s) => !s.ready) ? 3000 : 30000),
    })
    const [creating, setCreating] = useState(false)
    const servers = data.data?.servers ?? []
    return (
        <>
            <div className="flex flex-wrap items-center justify-between gap-2">
                <h1 className="text-xl font-bold">{t('Databases')}</h1>
                <Button icon="plus" disabled={!data.data} onClick={() => setCreating(true)}>{t('Create server')}</Button>
            </div>
            {data.error && <Alert>{data.error.message}</Alert>}
            {data.data && servers.length === 0 && (
                <p className="rounded-box border border-dashed border-base-300 p-6 text-center text-sm opacity-60">{t('No database servers yet.')}</p>
            )}
            {servers.map((s) => <ServerCard key={s.name} server={s} />)}
            {creating && data.data && <CreateServer versions={data.data.versions} onClose={() => setCreating(false)} />}
        </>
    )
}

type Dialog =
    | { kind: 'database' | 'user' | 'delete' }
    | { kind: 'drop' | 'connect'; database: string }

function ServerCard({ server }: { server: Server }) {
    const { t } = useTranslation()
    const [dialog, setDialog] = useState<Dialog | null>(null)
    const close = () => setDialog(null)
    const path = `/databases/${server.name}`
    const dropUser = useAction((user: string) => api('DELETE', `${path}/users/${user}`))
    return (
        <Card icon="database" title={<span className="font-mono">{server.name}</span>} actions={<>
            <Button kind="ghost" icon="trash" onClick={() => setDialog({ kind: 'delete' })}>{t('Delete server')}</Button>
        </>}>
            <div className="flex flex-wrap items-center gap-2 text-sm">
                <span className="badge badge-soft badge-primary badge-sm">PostgreSQL {server.version}</span>
                <Pill value={server.ready ? 'ready' : 'starting'} />
                <span className="flex items-center gap-1 font-mono text-xs opacity-70">
                    {server.host}:5432<CopyButton value={server.host} label={`${t('Copy')} ${t('Host')}`} />
                </span>
            </div>

            <Section title={t('Databases')} action={<Button kind="secondary" icon="plus" disabled={!server.ready} onClick={() => setDialog({ kind: 'database' })}>{t('New database')}</Button>}>
                {server.databases.length === 0 ? <p className="text-xs opacity-60">{t('None yet.')}</p> : (
                    <ul className="divide-y divide-base-300">
                        {server.databases.map((d) => (
                            <li key={d.name} className="flex items-center gap-2 py-1.5">
                                <span className="min-w-0 flex-1">
                                    <span className="block truncate font-mono text-sm">{d.name}</span>
                                    <span className="flex items-center gap-1 truncate text-xs opacity-60"><Icon name="user" />{d.owner}</span>
                                </span>
                                <Button kind="secondary" icon="plugs-connected" onClick={() => setDialog({ kind: 'connect', database: d.name })}>{t('Connect')}</Button>
                                <Button kind="ghost" icon="trash" aria-label={`${t('Delete')} ${d.name}`} disabled={!server.ready} onClick={() => setDialog({ kind: 'drop', database: d.name })} />
                            </li>
                        ))}
                    </ul>
                )}
            </Section>

            <Section title={t('Users')} action={<Button kind="secondary" icon="user-plus" disabled={!server.ready} onClick={() => setDialog({ kind: 'user' })}>{t('New user')}</Button>}>
                {server.users.length === 0 ? <p className="text-xs opacity-60">{t('None yet.')}</p> : (
                    <ul className="flex flex-wrap gap-2">
                        {server.users.map((u) => (
                            <li key={u} className="flex items-center gap-1 rounded-field border border-base-300 pl-2 font-mono text-sm">
                                <Icon name="user" className="opacity-60" />{u}
                                <Button kind="ghost" icon="x" aria-label={`${t('Delete')} ${u}`} disabled={!server.ready || dropUser.busy}
                                    onClick={() => confirm(`${t('Delete this user?')} ${u}`) && dropUser.run(u)} />
                            </li>
                        ))}
                    </ul>
                )}
                <Status action={dropUser} />
            </Section>

            {dialog?.kind === 'database' && <NewDatabase server={server} onClose={close} />}
            {dialog?.kind === 'user' && <NewUser path={path} onClose={close} />}
            {dialog?.kind === 'connect' && <Connect path={path} database={dialog.database} onClose={close} />}
            {dialog?.kind === 'drop' && (
                <Confirm title={t('Delete database')} name={dialog.database} warning={t('All its data is deleted. This cannot be undone.')}
                    path={`${path}/databases/${dialog.database}`} onClose={close} />
            )}
            {dialog?.kind === 'delete' && (
                <Confirm title={t('Delete server')} name={server.name} warning={t('All its databases and users are deleted. This cannot be undone.')}
                    path={path} onClose={close} />
            )}
        </Card>
    )
}

function Section({ title, action, children }: { title: string; action: ReactNode; children: ReactNode }) {
    return (
        <div className="space-y-2 rounded-box border border-base-300 p-3">
            <div className="flex items-center justify-between gap-2"><h3 className="text-sm font-bold">{title}</h3>{action}</div>
            {children}
        </div>
    )
}

function submit(run: () => void) {
    return (e: FormEvent) => {
        e.preventDefault()
        run()
    }
}

function CreateServer({ versions, onClose }: { versions: string[]; onClose: () => void }) {
    const { t } = useTranslation()
    const [name, setName] = useState('')
    const [version, setVersion] = useState(versions[0])
    const create = useAction(() => api('POST', '/databases', { name, version }), onClose)
    return (
        <Modal icon="database" title={t('Create server')} onClose={onClose}>
            <form className="space-y-3" onSubmit={submit(() => create.run())}>
                <Field label={t('Name')} hint={t('Lower case letters, digits and dashes.')}>
                    <Input autoFocus value={name} onChange={(e) => setName(e.target.value)} />
                </Field>
                <Field label={t('PostgreSQL version')}>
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

function Confirm({ title, name, warning, path, onClose }: { title: string; name: string; warning: string; path: string; onClose: () => void }) {
    const { t } = useTranslation()
    const [typed, setTyped] = useState('')
    const remove = useAction(() => api('DELETE', path), onClose)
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
