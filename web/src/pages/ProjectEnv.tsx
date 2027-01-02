import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useParams } from 'react-router-dom'
import { api, type App } from '../api'
import { Alert, Button, Card, Icon, Input, Status, useAction, useTitle } from '../ui'
import { toDraft } from './AppPage'
import { inside, projectPaths, useProjects } from './Apps'
import EnvRows from './app/EnvRows'

type Env = App['envVars']

/** Shows and edits the variables of every app in a project, sub-projects included. */
export default function ProjectEnv() {
    const { t } = useTranslation()
    const { id = '' } = useParams()
    const projects = useProjects()
    const apps = useQuery({ queryKey: ['apps'], queryFn: () => api<App[]>('GET', '/apps') })
    const client = useQueryClient()
    const [edits, setEdits] = useState<Record<string, Env>>({})
    const [search, setSearch] = useState('')
    const paths = projectPaths(projects.data ?? [])
    const title = paths.find((p) => p.id === id)?.label
    useTitle(title ? `${title} · ${t('Variables')}` : t('Variables'))

    const services = inside(id, projects.data ?? [], apps.data ?? []).sort((a, b) => a.name.localeCompare(b.name))
    const changed = services.filter((a) => edits[a.name] && JSON.stringify(edits[a.name]) !== JSON.stringify(a.envVars))
    const forget = (name: string) => setEdits((all) => Object.fromEntries(Object.entries(all).filter(([n]) => n !== name)))

    // One at a time. Those saved before a failure stay saved; the rest keep their edits.
    const save = useAction(async () => {
        try {
            for (const app of changed) {
                // Only the variables come from this page; other settings may have changed since it loaded.
                const current = await api<App>('GET', `/apps/${app.name}`)
                try {
                    await api('PUT', `/apps/${app.name}`, { ...toDraft(current), envVars: edits[app.name] })
                } catch (e) {
                    throw new Error(`${app.name}: ${(e as Error).message}`)
                }
                await client.invalidateQueries({ queryKey: ['apps'] })
                forget(app.name)
            }
        } finally {
            await client.invalidateQueries({ queryKey: ['apps'] })
        }
    })

    const error = projects.error ?? apps.error
    if (error) return <Alert>{error.message}</Alert>
    if (!projects.data || !apps.data) return <span className="loading loading-spinner" />
    if (!title) return <Alert>{t('This project does not exist.')}</Alert>

    const query = search.trim().toLowerCase()
    // A service found by its name shows everything, one found by a variable only the matches.
    const byName = (a: App) => a.name.toLowerCase().includes(query)
    const matches = (key: string) => !key || key.toLowerCase().includes(query)
    const shown = services.filter((a) => byName(a) || (edits[a.name] ?? a.envVars).some((e) => matches(e.key) && e.key))

    return (
        <>
            <h1 className="flex flex-wrap items-center gap-2 text-xl font-bold">
                <Icon name="brackets-curly" className="text-primary" />
                <Link to="/" className="opacity-50">~/apps/</Link>{title} · {t('Variables')}
            </h1>
            <Input type="search" aria-label={t('Search services and variables')} placeholder={t('Search services and variables')} value={search} onChange={(e) => setSearch(e.target.value)} />
            {services.length === 0 && <p className="text-sm opacity-60">{t('No apps in this project.')}</p>}
            {services.length > 0 && shown.length === 0 && <p className="text-sm opacity-60">{t('Nothing matches.')}</p>}
            {shown.map((app) => (
                <Card key={app.name} icon="cube" title={<Link className="link-hover font-mono" to={`/apps/${app.name}?tab=config`}>{app.name}</Link>}
                    actions={changed.includes(app) && <Button kind="ghost" icon="arrow-counter-clockwise" disabled={save.busy} onClick={() => forget(app.name)}>{t('Discard')}</Button>}>
                    <EnvRows saved={app.envVars} items={edits[app.name] ?? app.envVars}
                        onChange={(envVars) => setEdits((all) => ({ ...all, [app.name]: envVars }))}
                        hidden={byName(app) ? undefined : (e) => !matches(e.key)} />
                </Card>
            ))}
            {(changed.length > 0 || save.error) && (
                <div className="sticky bottom-20 z-10 space-y-2 rounded-box border border-primary bg-base-100 p-3 shadow-xl sm:bottom-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="text-sm">{t('Unsaved changes in')} <span className="font-mono">{changed.map((a) => a.name).join(', ')}</span></span>
                        <span className="flex w-full gap-2 *:flex-1 sm:w-auto sm:*:flex-none">
                            <Button icon="arrow-counter-clockwise" kind="secondary" disabled={save.busy} onClick={() => setEdits({})}>{t('Discard all')}</Button>
                            <Button icon="floppy-disk" disabled={save.busy || changed.length === 0} onClick={() => save.run()}>{t('Save and apply')}</Button>
                        </span>
                    </div>
                    <Status action={save} />
                </div>
            )}
        </>
    )
}
