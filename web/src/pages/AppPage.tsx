import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate, useParams } from 'react-router-dom'
import { api, type App, type AppUpdate } from '../api'
import { Alert, Button, Card, Check, Status, useAction } from '../ui'
import Config from './app/Config'
import Deploy from './app/Deploy'
import Http from './app/Http'
import Monitor from './app/Monitor'

export type Draft = { value: AppUpdate; set: (patch: Partial<AppUpdate>) => void }

function toDraft(a: App): AppUpdate {
    return {
        projectId: a.projectId, description: a.description, tags: a.tags, instanceCount: a.instanceCount,
        notExposed: a.notExposed, containerHttpPort: a.containerHttpPort, forceSsl: a.forceSsl, websocket: a.websocket,
        nodeId: a.nodeId, envVars: a.envVars, volumes: a.volumes, ports: a.ports, redirectDomain: a.redirectDomain,
        redirectCode: a.redirectCode, nginxTemplate: a.nginxTemplate, serviceOverride: a.serviceOverride,
        definitionPath: a.definitionPath,
        basicAuth: a.basicAuth ? { user: a.basicAuth.user, password: '' } : null,
        git: a.git ? { repo: a.git.repo, branch: a.git.branch, user: a.git.user, password: '', sshKey: '' } : null,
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
    const [tab, setTab] = useState('deploy')
    const [draft, setDraft] = useState(() => toDraft(app))
    const [dirty, setDirty] = useState(false)
    const value = dirty ? draft : toDraft(app)
    const edit: Draft = { value, set: (patch) => { setDraft({ ...value, ...patch }); setDirty(true) } }
    const save = useAction(async () => {
        await api('PUT', `/apps/${app.name}`, value)
        setDirty(false)
    })
    const tabs = [['deploy', t('Deployment')], ['config', t('Configuration')], ['http', t('HTTP')], ['monitor', t('Logs and status')], ['danger', t('Danger zone')]]

    return (
        <>
            <div className="flex items-baseline justify-between">
                <h1 className="text-xl font-semibold">{app.name}</h1>
                {app.defaultDomain && !app.notExposed && (
                    <a className="text-sm text-indigo-600 dark:text-indigo-400" target="_blank" rel="noreferrer"
                        href={`${app.subdomainSsl ? 'https' : 'http'}://${app.defaultDomain}`}>{app.defaultDomain}</a>
                )}
            </div>
            <div className="flex flex-wrap gap-1 border-b border-slate-200 dark:border-slate-800">
                {tabs.map(([id, label]) => (
                    <button key={id} type="button" onClick={() => setTab(id)}
                        className={`cursor-pointer border-b-2 px-3 py-2 text-sm ${tab === id ? 'border-indigo-500 font-medium' : 'border-transparent text-slate-500'}`}>
                        {label}
                    </button>
                ))}
            </div>
            {tab === 'deploy' && <Deploy app={app} draft={edit} />}
            {tab === 'config' && <Config app={app} draft={edit} />}
            {tab === 'http' && <Http app={app} draft={edit} />}
            {tab === 'monitor' && <Monitor app={app} />}
            {tab === 'danger' && <Danger app={app} />}
            {(dirty || save.error) && (
                <div className="sticky bottom-3 space-y-2 rounded-lg border border-indigo-300 bg-white p-3 shadow-lg dark:border-indigo-800 dark:bg-slate-900">
                    <div className="flex items-center justify-between gap-2">
                        <span className="text-sm">{t('You have unsaved changes.')}</span>
                        <span className="flex gap-2">
                            <Button kind="secondary" onClick={() => setDirty(false)}>{t('Discard')}</Button>
                            <Button disabled={save.busy} onClick={() => save.run()}>{t('Save and apply')}</Button>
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
    const navigate = useNavigate()
    const [newName, setNewName] = useState('')
    const [confirmName, setConfirmName] = useState('')
    const [volumes, setVolumes] = useState(false)
    const rename = useAction(() => api('POST', `/apps/${app.name}/rename`, { newName }), () => navigate(`/apps/${newName}`))
    const remove = useAction(() => api('POST', '/apps/delete', { names: [app.name], deleteVolumes: volumes }), () => navigate('/'))
    return (
        <>
            <Card title={t('Rename app')}>
                <p className="text-sm text-slate-500">{t('The subdomain changes with the name, and its certificate must be requested again.')}</p>
                <div className="flex gap-2">
                    <input value={newName} onChange={(e) => setNewName(e.target.value)} placeholder={t('New name')} />
                    <Button kind="secondary" disabled={!newName || rename.busy} onClick={() => rename.run()}>{t('Rename')}</Button>
                </div>
                <Status action={rename} />
            </Card>
            <Card title={t('Delete app')}>
                <p className="text-sm text-slate-500">{t('Type the app name to confirm. This cannot be undone.')}</p>
                <input value={confirmName} onChange={(e) => setConfirmName(e.target.value)} placeholder={app.name} />
                {app.persistent && <Check label={t('Also delete its volumes')} checked={volumes} onChange={setVolumes} />}
                <Button kind="danger" disabled={confirmName !== app.name || remove.busy} onClick={() => remove.run()}>{t('Delete')}</Button>
                <Status action={remove} />
            </Card>
        </>
    )
}
