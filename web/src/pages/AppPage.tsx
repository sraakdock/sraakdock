import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { api, type App, type AppUpdate, mainAddress } from '../api'
import { Restart, Alert, Button, Card, Check, Modal, Status, useAction, Input, Icon } from '../ui'
import Config from './app/Config'
import Deploy from './app/Deploy'
import Http from './app/Http'
import Monitor from './app/Monitor'

export type Draft = { value: AppUpdate; set: (patch: Partial<AppUpdate>) => void; reset: () => void }

export function toDraft(a: App): AppUpdate {
    return {
        projectId: a.projectId, description: a.description, tags: a.tags, instanceCount: a.instanceCount,
        notExposed: a.notExposed, containerHttpPort: a.containerHttpPort, websocket: a.websocket, cors: a.cors,
        nodeId: a.nodeId, envVars: a.envVars, envInBuild: a.envInBuild, volumes: a.volumes, ports: a.ports, redirectDomain: a.redirectDomain,
        redirectCode: a.redirectCode, nginxTemplate: a.nginxTemplate, serviceOverride: a.serviceOverride, dynamicDomains: a.dynamicDomains,
        basicAuth: a.basicAuth ? { user: a.basicAuth.user, password: '' } : null,
        git: a.git ? { repo: a.git.repo, branch: a.git.branch, user: a.git.user, password: '', sshKey: '', github: a.git.github } : null,
    }
}

export default function AppPage() {
    const { name = '' } = useParams()
    const app = useQuery({ queryKey: ['app', name], queryFn: () => api<App>('GET', `/apps/${name}`), refetchInterval: 4000 })
    if (app.error) return <Alert>{app.error.message}</Alert>
    // The key restarts the editor when another app is opened.
    return app.data ? <Editor key={name} app={app.data} /> : null
}

function Editor({ app }: { app: App }) {
    const { t } = useTranslation()
    // The tab is in the address, so reloading or sharing the link keeps it.
    const [params, setParams] = useSearchParams()
    const [draft, setDraft] = useState(() => toDraft(app))
    const [dirty, setDirty] = useState(false)
    const value = dirty ? draft : toDraft(app)
    const edit: Draft = { value, set: (patch) => { setDraft({ ...value, ...patch }); setDirty(true) }, reset: () => setDirty(false) }
    const save = useAction(async () => {
        await api('PUT', `/apps/${app.name}`, value)
        setDirty(false)
    })
    // [id, name, name under the icon on a phone, icon]
    const tabs = [
        ['monitor', t('Logs and status'), t('Logs'), 'pulse'], ['http', t('HTTP'), t('HTTP'), 'globe'],
        ['config', t('Configuration'), t('Config'), 'sliders-horizontal'], ['deploy', t('Deployment'), t('Deploy'), 'rocket-launch'],
        ['danger', t('Danger zone'), t('Danger'), 'warning-octagon'],
    ]
    const tab = tabs.find(([id]) => id === params.get('tab'))?.[0] ?? 'monitor'
    const setTab = (id: string) => setParams(id === 'monitor' ? {} : { tab: id }, { replace: true })

    return (
        <>
            <div className="flex flex-wrap items-baseline justify-between gap-2">
                <h1 className="text-xl font-semibold"><Icon name="cube" className="mr-2 align-middle text-primary" /><Link to="/" className="opacity-50">~/apps/</Link>{app.name}</h1>
                <div className="flex flex-wrap items-center gap-3">
                    {mainAddress(app).domain && !app.notExposed && (
                        <a className="text-sm link link-primary font-mono" target="_blank" rel="noreferrer"
                            href={mainAddress(app).url}>{mainAddress(app).domain}</a>
                    )}
                    <Restart path={`/apps/${app.name}`} disabled={app.instanceCount === 0}
                        warning={t('Replaces every instance. Nothing is rebuilt, and unsaved changes are not applied.')} />
                </div>
            </div>
            <div role="tablist" className="tabs tabs-border grid grid-cols-5 sm:flex">
                {tabs.map(([id, label, short, icon]) => (
                    <button key={id} type="button" role="tab" aria-selected={tab === id} aria-label={label} onClick={() => setTab(id)}
                        className={`tab h-auto flex-col gap-1 px-0 py-2 whitespace-nowrap sm:flex-row sm:gap-1.5 sm:px-3 ${tab === id ? 'tab-active' : ''}`}>
                        <Icon name={icon} className="text-xl sm:text-base" />
                        <span className="text-[11px] sm:hidden">{short}</span>
                        <span className="hidden sm:inline">{label}</span>
                    </button>
                ))}
            </div>
            {tab === 'deploy' && <Deploy app={app} draft={edit} />}
            {tab === 'config' && <Config app={app} draft={edit} />}
            {tab === 'http' && <Http app={app} draft={edit} />}
            {tab === 'monitor' && <Monitor path={`/apps/${app.name}`} name={app.name} instances={app.instanceCount} />}
            {tab === 'danger' && <Danger app={app} />}
            {(dirty || save.error) && (
                <div className="sticky bottom-20 z-10 sm:bottom-3 space-y-2 rounded-box border border-primary bg-base-100 p-3 shadow-xl">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="text-sm">{t('You have unsaved changes.')}</span>
                        <span className="flex w-full gap-2 *:flex-1 sm:w-auto sm:*:flex-none">
                            <Button icon="arrow-counter-clockwise" kind="secondary" onClick={() => setDirty(false)}>{t('Discard')}</Button>
                            <Button icon="floppy-disk" disabled={save.busy} onClick={() => save.run()}>{t('Save and apply')}</Button>
                        </span>
                    </div>
                    <Status action={save} />
                </div>
            )}
        </>
    )
}

function Danger({ app }: { app: App }) {
    const { t } = useTranslation()
    const [open, setOpen] = useState<'rename' | 'delete'>()
    const close = () => setOpen(undefined)
    return (
        <Card icon="warning-octagon" title={t('Danger zone')}>
            <div className="flex flex-wrap gap-2">
                <Button icon="pencil-simple" kind="secondary" onClick={() => setOpen('rename')}>{t('Rename app')}</Button>
                <Button icon="trash" kind="danger" onClick={() => setOpen('delete')}>{t('Delete app')}</Button>
            </div>
            {open === 'rename' && <RenameApp app={app} onClose={close} />}
            {open === 'delete' && <DeleteApp app={app} onClose={close} />}
        </Card>
    )
}

function RenameApp({ app, onClose }: { app: App; onClose: () => void }) {
    const { t } = useTranslation()
    const navigate = useNavigate()
    const [newName, setNewName] = useState('')
    const rename = useAction(() => api('POST', `/apps/${app.name}/rename`, { newName }), () => navigate(`/apps/${newName}`))
    return (
        <Modal icon="pencil-simple" title={t('Rename app')} onClose={onClose}>
            <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); rename.run() }}>
                <p className="text-sm opacity-60">{t('The subdomain changes with the name, and its certificate must be requested again.')}</p>
                <Input autoFocus value={newName} onChange={(e) => setNewName(e.target.value)} placeholder={t('New name')} />
                <Button type="submit" icon="pencil-simple" className="w-full" disabled={!newName || rename.busy}>{t('Rename')}</Button>
                <Status action={rename} />
            </form>
        </Modal>
    )
}

function DeleteApp({ app, onClose }: { app: App; onClose: () => void }) {
    const { t } = useTranslation()
    const navigate = useNavigate()
    const [confirmName, setConfirmName] = useState('')
    const [volumes, setVolumes] = useState(false)
    const remove = useAction(() => api('POST', '/apps/delete', { names: [app.name], deleteVolumes: volumes }), () => navigate('/'))
    return (
        <Modal icon="trash" title={t('Delete app')} onClose={onClose}>
            <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); if (confirmName === app.name) remove.run() }}>
                <p className="text-sm opacity-60">{t('Type the app name to confirm. This cannot be undone.')}</p>
                <Input autoFocus value={confirmName} onChange={(e) => setConfirmName(e.target.value)} placeholder={app.name} />
                {app.volumes.length > 0 && <Check label={t('Also delete its volumes')} checked={volumes} onChange={setVolumes} />}
                <Button type="submit" kind="danger" icon="trash" className="w-full" disabled={confirmName !== app.name || remove.busy}>{t('Delete')}</Button>
                <Status action={remove} />
            </form>
        </Modal>
    )
}
