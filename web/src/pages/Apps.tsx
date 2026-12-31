import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { api, type App, type Project } from '../api'
import { Alert, Button, Card, Check, Field, Pill, Status, useAction } from '../ui'

/** Projects in tree order with their full path as the label. */
export function projectPaths(projects: Project[], parent = '', prefix = ''): { id: string; label: string }[] {
    return projects
        .filter((p) => p.parentId === parent)
        .sort((a, b) => a.name.localeCompare(b.name))
        .flatMap((p) => [{ id: p.id, label: prefix + p.name }, ...projectPaths(projects, p.id, `${prefix}${p.name} / `)])
}

export const useProjects = () => useQuery({ queryKey: ['projects'], queryFn: () => api<Project[]>('GET', '/projects') })

export default function Apps() {
    const { t } = useTranslation()
    const apps = useQuery({ queryKey: ['apps'], queryFn: () => api<App[]>('GET', '/apps'), refetchInterval: 5000 })
    const projects = useProjects()
    const [name, setName] = useState('')
    const [projectId, setProjectId] = useState('')
    const [persistent, setPersistent] = useState(false)
    const [filter, setFilter] = useState('')
    const [selected, setSelected] = useState<string[]>([])
    const [volumes, setVolumes] = useState(false)
    const create = useAction(() => api('POST', '/apps', { name, projectId, persistent }), () => setName(''))
    const remove = useAction(() => api('POST', '/apps/delete', { names: selected, deleteVolumes: volumes }), () => setSelected([]))

    const paths = projectPaths(projects.data ?? [])
    const match = (a: App) => [a.name, a.description, ...a.tags].join(' ').toLowerCase().includes(filter.toLowerCase())
    const groups = [{ id: '', label: t('No project') }, ...paths]
        .map((g) => ({ ...g, apps: (apps.data ?? []).filter((a) => a.projectId === g.id && match(a)) }))
        .filter((g) => g.apps.length > 0)

    return (
        <>
            <Card title={t('Create app')}>
                <form className="flex flex-wrap items-end gap-3" onSubmit={(e) => { e.preventDefault(); create.run() }}>
                    <div className="min-w-48 flex-1">
                        <Field label={t('Name')}>
                            <input value={name} onChange={(e) => setName(e.target.value)} placeholder="my-app" />
                        </Field>
                    </div>
                    <Field label={t('Project')}>
                        <select value={projectId} onChange={(e) => setProjectId(e.target.value)}>
                            <option value="">{t('No project')}</option>
                            {paths.map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}
                        </select>
                    </Field>
                    <Check label={t('Has persistent data')} checked={persistent} onChange={setPersistent} />
                    <Button type="submit" disabled={!name || create.busy}>{t('Create')}</Button>
                </form>
                <Status action={create} />
            </Card>

            <Card title={t('Apps')} actions={<input placeholder={t('Search')} value={filter} onChange={(e) => setFilter(e.target.value)} />}>
                {apps.error && <Alert>{apps.error.message}</Alert>}
                {apps.data?.length === 0 && <p className="text-sm text-slate-500">{t('No apps yet.')}</p>}
                {groups.map((g) => (
                    <div key={g.id}>
                        <h3 className="mt-2 text-sm font-medium text-slate-500">{g.label}</h3>
                        <table>
                            <tbody>
                                {g.apps.map((a) => (
                                    <tr key={a.name}>
                                        <td className="w-8">
                                            <input type="checkbox" aria-label={a.name} checked={selected.includes(a.name)}
                                                onChange={(e) => setSelected(e.target.checked ? [...selected, a.name] : selected.filter((x) => x !== a.name))} />
                                        </td>
                                        <td>
                                            <Link className="font-medium text-indigo-600 dark:text-indigo-400" to={`/apps/${a.name}`}>{a.name}</Link>{' '}
                                            {a.tags.map((tag) => <Pill key={tag} value={tag} />)}
                                            <div className="text-xs text-slate-500">{a.description}</div>
                                        </td>
                                        <td>{a.building ? <Pill value="building" /> : a.deployedVersion ? `v${a.deployedVersion}` : t('Not deployed')}</td>
                                        <td>×{a.instanceCount}</td>
                                        <td className="text-right">
                                            {!a.notExposed && a.defaultDomain && (
                                                <a className="text-sm text-slate-500" target="_blank" rel="noreferrer"
                                                    href={`${a.subdomainSsl ? 'https' : 'http'}://${a.defaultDomain}`}>{t('Open')}</a>
                                            )}
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                ))}
                {selected.length > 0 && (
                    <div className="flex items-center gap-3">
                        <Check label={t('Also delete their volumes')} checked={volumes} onChange={setVolumes} />
                        <Button kind="danger" onClick={() => confirm(`${t('Delete these apps?')} ${selected.join(', ')}`) && remove.run()}>
                            {t('Delete selected')}
                        </Button>
                    </div>
                )}
                <Status action={remove} />
            </Card>

            <Projects projects={projects.data ?? []} />
        </>
    )
}

function Projects({ projects }: { projects: Project[] }) {
    const { t } = useTranslation()
    const [name, setName] = useState('')
    const [parentId, setParentId] = useState('')
    const paths = projectPaths(projects)
    const create = useAction(() => api('POST', '/projects', { id: '', name, parentId, description: '' }), () => setName(''))
    const rename = useAction((p: Project) => api('PUT', `/projects/${p.id}`, p))
    const remove = useAction((id: string) => api('DELETE', `/projects/${id}`))
    return (
        <Card title={t('Projects')}>
            {paths.map(({ id, label }) => {
                const p = projects.find((x) => x.id === id)!
                return (
                    <div key={id} className="flex items-center justify-between text-sm">
                        <span>{label}</span>
                        <span>
                            <Button kind="ghost" onClick={() => { const n = prompt(t('New name'), p.name); if (n) rename.run({ ...p, name: n }) }}>{t('Rename')}</Button>
                            <Button kind="ghost" onClick={() => remove.run(id)}>{t('Delete')}</Button>
                        </span>
                    </div>
                )
            })}
            <form className="flex flex-wrap gap-2" onSubmit={(e) => { e.preventDefault(); create.run() }}>
                <input className="max-w-56" placeholder={t('New project name')} value={name} onChange={(e) => setName(e.target.value)} />
                <select className="max-w-56" value={parentId} onChange={(e) => setParentId(e.target.value)}>
                    <option value="">{t('Top level')}</option>
                    {paths.map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}
                </select>
                <Button type="submit" kind="secondary" disabled={!name}>{t('Add project')}</Button>
            </form>
            <Status action={create} />
            <Status action={rename} />
            <Status action={remove} />
        </Card>
    )
}
