import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { api, type App, type Project, mainAddress } from '../api'
import ImportStack from './ImportStack'
import { Alert, Button, Check, Field, Icon, Input, Modal, Select, Status, useAction } from '../ui'

/** Projects in tree order with their full path as the label. */
export function projectPaths(projects: Project[], parent = '', prefix = ''): { id: string; label: string }[] {
    return projects
        .filter((p) => p.parentId === parent)
        .sort((a, b) => a.name.localeCompare(b.name))
        .flatMap((p) => [{ id: p.id, label: prefix + p.name }, ...projectPaths(projects, p.id, `${prefix}${p.name} / `)])
}

export const useProjects = () => useQuery({ queryKey: ['projects'], queryFn: () => api<Project[]>('GET', '/projects') })

/** Which pop-up is open: a new app in a project, or a project being made or renamed. */
type Dialog = { kind: 'app'; projectId: string } | { kind: 'project'; project: Partial<Project> }

type Actions = {
    open: (d: Dialog) => void
    removeProject: (p: Project) => void
    /** Undefined unless apps are being picked for deletion. */
    selected?: string[]
    toggle: (name: string) => void
}

export default function Apps() {
    const { t } = useTranslation()
    const apps = useQuery({
        queryKey: ['apps'], queryFn: () => api<App[]>('GET', '/apps'),
        refetchInterval: (q) => (q.state.data?.some((a) => a.building) ? 2000 : 5000),
    })
    const projects = useProjects()
    const [filter, setFilter] = useState('')
    const [dialog, setDialog] = useState<Dialog | null>(null)
    const [selected, setSelected] = useState<string[] | undefined>()
    const [volumes, setVolumes] = useState(false)
    const remove = useAction(() => api('POST', '/apps/delete', { names: selected, deleteVolumes: volumes }), () => setSelected(undefined))
    const removeProject = useAction((id: string) => api('DELETE', `/projects/${id}`))

    const all = apps.data ?? []
    const folders = projects.data ?? []
    const query = filter.trim().toLowerCase()
    const shown = all.filter((a) => [a.name, a.description, ...a.tags].join(' ').toLowerCase().includes(query))
    const loose = shown.filter((a) => !folders.some((p) => p.id === a.projectId))
    const actions: Actions = {
        open: setDialog,
        removeProject: (p) => confirm(`${t('Delete this project?')} ${p.name}`) && removeProject.run(p.id),
        selected,
        toggle: (name) => setSelected((s = []) => (s.includes(name) ? s.filter((x) => x !== name) : [...s, name])),
    }
    const counts = [
        ['squares-four', all.length, t('apps')],
        ['folders', folders.length, t('projects')],
        ['stack', all.reduce((n, a) => n + a.instanceCount, 0), t('instances')],
        ['lock-simple', all.filter((a) => a.subdomainSsl || a.domains.some((d) => d.ssl)).length, t('with HTTPS')],
    ] as const

    return (
        <>
            <div className="flex flex-wrap items-center justify-between gap-3">
                <div>
                    <h1 className="text-xl font-bold">{t('Apps')}</h1>
                    <div className="flex flex-wrap gap-x-3 text-xs opacity-60">
                        {counts.map(([icon, value, label]) => (
                            <span key={label} className="flex items-center gap-1"><Icon name={icon} /><b className="font-mono">{value}</b> {label}</span>
                        ))}
                    </div>
                </div>
                <div className="flex gap-2">
                    <Button kind="secondary" icon="folder-plus" onClick={() => setDialog({ kind: 'project', project: {} })}>{t('New project')}</Button>
                    <Button icon="plus" onClick={() => setDialog({ kind: 'app', projectId: '' })}>{t('Create app')}</Button>
                </div>
            </div>
            <div className="flex gap-2">
                <label className="input input-sm w-full">
                    <Icon name="magnifying-glass" className="opacity-60" />
                    <input type="search" aria-label={t('Search')} placeholder={t('Search apps and tags')} value={filter} onChange={(e) => setFilter(e.target.value)} />
                </label>
                {all.length > 0 && (
                    <Button kind={selected ? 'primary' : 'secondary'} icon="check-square" onClick={() => setSelected(selected ? undefined : [])}>{t('Select')}</Button>
                )}
            </div>
            {apps.error && <Alert>{apps.error.message}</Alert>}
            <Status action={removeProject} />
            <BuildQueue apps={all} />

            {apps.data?.length === 0 && folders.length === 0 && (
                <div className="rounded-box border border-dashed border-base-300 p-10 text-center">
                    <Icon name="rocket-launch" className="text-4xl text-primary" />
                    <p className="mt-2 text-sm opacity-60">{t('No apps yet.')}</p>
                </div>
            )}
            {query && shown.length === 0 && <p className="text-sm opacity-60">{t('Nothing matches your search.')}</p>}

            <Tree parent="" projects={folders} apps={shown} searching={!!query} actions={actions} />
            {loose.length > 0 && (
                <section className="space-y-2">
                    {folders.length > 0 && <h2 className="flex items-center gap-2 text-sm font-bold opacity-60"><Icon name="tray" />{t('Not in a project')}</h2>}
                    <Grid apps={loose} actions={actions} />
                </section>
            )}

            {selected && (
                <div className="sticky bottom-20 z-10 space-y-2 rounded-box border border-error bg-base-100 p-3 shadow-xl sm:bottom-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="text-sm">{selected.length} {t('selected')}</span>
                        <Check label={t('Also delete their volumes')} checked={volumes} onChange={setVolumes} />
                        <span className="flex gap-2">
                            <Button kind="secondary" icon="x" onClick={() => setSelected(undefined)}>{t('Cancel')}</Button>
                            <Button kind="danger" icon="trash" disabled={!selected.length || remove.busy}
                                onClick={() => confirm(`${t('Delete these apps?')} ${selected.join(', ')}`) && remove.run()}>{t('Delete selected')}</Button>
                        </span>
                    </div>
                    <Status action={remove} />
                </div>
            )}

            {dialog?.kind === 'app' && <CreateApp projectId={dialog.projectId} projects={folders} onClose={() => setDialog(null)} />}
            {dialog?.kind === 'project' && <ProjectForm project={dialog.project} projects={folders} onClose={() => setDialog(null)} />}
        </>
    )
}

/** The apps of a project and of everything inside it. */
export function inside(id: string, projects: Project[], apps: App[]): App[] {
    return [...apps.filter((a) => a.projectId === id), ...projects.filter((p) => p.parentId === id).flatMap((p) => inside(p.id, projects, apps))]
}

function Tree({ parent, projects, apps, searching, actions }: { parent: string; projects: Project[]; apps: App[]; searching: boolean; actions: Actions }) {
    return (
        <>
            {projects
                .filter((p) => p.parentId === parent && (!searching || inside(p.id, projects, apps).length > 0))
                .sort((a, b) => a.name.localeCompare(b.name))
                .map((p) => <Folder key={p.id} project={p} projects={projects} apps={apps} searching={searching} actions={actions} />)}
        </>
    )
}

function Folder({ project, projects, apps, searching, actions }: { project: Project; projects: Project[]; apps: App[]; searching: boolean; actions: Actions }) {
    const { t } = useTranslation()
    const key = `sraakdock-closed-${project.id}`
    const [closed, setClosed] = useState(() => localStorage.getItem(key) === '1')
    const open = searching || !closed
    const own = apps.filter((a) => a.projectId === project.id)
    const count = inside(project.id, projects, apps).length
    const empty = count === 0 && !projects.some((p) => p.parentId === project.id)
    const toggle = () => {
        localStorage.setItem(key, closed ? '0' : '1')
        setClosed(!closed)
    }
    return (
        <section className="rounded-box border border-base-300 bg-base-100/60">
            <header className="flex items-center gap-1 p-2">
                <button type="button" aria-expanded={open} onClick={toggle} className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 px-1 text-left">
                    <Icon name={open ? 'caret-down' : 'caret-right'} className="opacity-60" />
                    <Icon name={open ? 'folder-open' : 'folder'} className="text-xl text-primary" />
                    <span className="truncate font-bold">{project.name}</span>
                    <span className="badge badge-sm badge-soft">{count}</span>
                </button>
                <div className="dropdown dropdown-end">
                    <div tabIndex={0} role="button" className="btn btn-ghost btn-sm" aria-label={t('Project actions')}><Icon name="dots-three" className="text-lg" /></div>
                    <ul tabIndex={0} className="dropdown-content menu z-20 w-52 rounded-box border border-base-300 bg-base-100 p-1 shadow-xl"
                        onClick={() => (document.activeElement as HTMLElement | null)?.blur()}>
                        <li><Link to={`/projects/${project.id}/env`}><Icon name="brackets-curly" />{t('Variables')}</Link></li>
                        <li><button type="button" onClick={() => actions.open({ kind: 'app', projectId: project.id })}><Icon name="plus" />{t('Create app here')}</button></li>
                        <li><button type="button" onClick={() => actions.open({ kind: 'project', project: { parentId: project.id } })}><Icon name="folder-plus" />{t('New project inside')}</button></li>
                        <li><button type="button" onClick={() => actions.open({ kind: 'project', project })}><Icon name="pencil-simple" />{t('Rename')}</button></li>
                        <li><button type="button" className="text-error" onClick={() => actions.removeProject(project)}><Icon name="trash" />{t('Delete')}</button></li>
                    </ul>
                </div>
            </header>
            {open && (
                <div className="space-y-3 border-t border-base-300 p-3">
                    <Tree parent={project.id} projects={projects} apps={apps} searching={searching} actions={actions} />
                    {own.length > 0 && <Grid apps={own} actions={actions} />}
                    {empty && (
                        <button type="button" onClick={() => actions.open({ kind: 'app', projectId: project.id })}
                            className="w-full cursor-pointer rounded-box border border-dashed border-base-300 p-4 text-sm opacity-60 hover:opacity-100">
                            <Icon name="plus" /> {t('Create the first app in this project')}
                        </button>
                    )}
                </div>
            )}
        </section>
    )
}

/** What is building now and what waits for it, across all projects. */
function BuildQueue({ apps }: { apps: App[] }) {
    const { t } = useTranslation()
    const active = apps.filter((a) => a.building).sort((a, b) => a.queuePosition - b.queuePosition)
    if (!active.length) return null
    const running = active.filter((a) => !a.queuePosition)
    const waiting = active.filter((a) => a.queuePosition)
    return (
        <section className="space-y-2 rounded-box border border-base-300 bg-base-100 p-3" aria-label={t('Build queue')}>
            {running.map((a) => (
                <Link key={a.name} to={`/apps/${a.name}?tab=deploy`} className="block space-y-1.5">
                    <span className="flex items-center gap-2 text-sm">
                        <Icon name="gear-six" className="animate-spin text-lg text-warning" />
                        <span className="truncate font-mono font-bold">{a.name}</span>
                        <span className="ml-auto opacity-60">{t('building')}</span>
                    </span>
                    <progress className="progress progress-warning block w-full" />
                </Link>
            ))}
            {waiting.length > 0 && (
                <div className="flex flex-wrap items-center gap-1.5 text-xs">
                    <span className="flex items-center gap-1 opacity-60"><Icon name="clock" />{t('Waiting')} ({waiting.length})</span>
                    {waiting.map((a, i) => (
                        <Link key={a.name} to={`/apps/${a.name}?tab=deploy`} className="badge badge-sm badge-outline font-mono">{i + 1}. {a.name}</Link>
                    ))}
                </div>
            )}
        </section>
    )
}

function Grid({ apps, actions }: { apps: App[]; actions: Actions }) {
    return (
        <ul className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {[...apps].sort((a, b) => a.name.localeCompare(b.name)).map((a) => <AppCard key={a.name} app={a} actions={actions} />)}
        </ul>
    )
}

function AppCard({ app: a, actions }: { app: App; actions: Actions }) {
    const { t } = useTranslation()
    const picking = actions.selected !== undefined
    const picked = actions.selected?.includes(a.name)
    const running = a.building && !a.queuePosition
    const [tone, state] = running ? ['loading loading-spinner loading-xs text-warning', t('building')]
        : a.building ? ['status-info', t('queued #{{n}}', { n: a.queuePosition })]
        : !a.deployedVersion ? ['status-neutral', t('Not deployed')]
        : a.instanceCount === 0 ? ['status-neutral', t('stopped')]
        : ['status-success', `v${a.deployedVersion}`]
    const { domain, secure, url } = mainAddress(a)
    return (
        // The name's link covers the card; the other controls sit above it.
        <li className={`relative flex flex-col gap-2 overflow-hidden rounded-box border bg-base-100 p-3 transition-colors hover:border-primary ${picked ? 'border-primary bg-primary/10' : running ? 'border-warning' : 'border-base-300'}`}>
            {running && <progress className="progress progress-warning absolute inset-x-0 top-0 h-1 rounded-none" />}
            <div className="flex items-start gap-2">
                <span className="grid size-9 shrink-0 place-items-center rounded-field bg-primary/15 text-primary">
                    <Icon name={a.volumes.length ? 'database' : a.notExposed ? 'gear' : 'globe'} className="text-lg" />
                </span>
                <div className="min-w-0 flex-1">
                    {picking ? (
                        <button type="button" className="block max-w-full cursor-pointer truncate font-mono font-bold after:absolute after:inset-0 after:z-[1]" onClick={() => actions.toggle(a.name)}>{a.name}</button>
                    ) : (
                        <Link to={`/apps/${a.name}`} className="block truncate font-mono font-bold after:absolute after:inset-0 after:z-[1]">{a.name}</Link>
                    )}
                    <div className="truncate text-xs opacity-60">{a.description || (a.notExposed ? t('Internal service') : domain)}</div>
                </div>
                {picking && <input type="checkbox" readOnly tabIndex={-1} className="checkbox checkbox-sm checkbox-primary" checked={picked} aria-label={a.name} />}
            </div>
            {a.tags.length > 0 && (
                <div className="flex flex-wrap gap-1">{a.tags.map((tag) => <span key={tag} className="badge badge-outline badge-xs">{tag}</span>)}</div>
            )}
            <div className="mt-auto flex items-center gap-3 border-t border-base-300 pt-2 text-xs">
                <span className="flex items-center gap-1.5"><span className={running ? tone : `status ${tone}`} />{state}</span>
                <span className="flex items-center gap-1 opacity-60" title={t('instances')}><Icon name="stack" />{a.instanceCount}</span>
                {secure && <span className="opacity-60" title="HTTPS"><Icon name="lock-simple" /></span>}
                {!a.notExposed && domain && !!a.deployedVersion && !picking && (
                    <a className="relative z-[2] ml-auto flex items-center gap-1 text-primary hover:underline" target="_blank" rel="noreferrer"
                        href={url}><Icon name="arrow-square-out" />{t('Open')}</a>
                )}
            </div>
        </li>
    )
}

function ProjectSelect({ value, onChange, projects }: { value: string; onChange: (id: string) => void; projects: Project[] }) {
    const { t } = useTranslation()
    return (
        <Select value={value} onChange={(e) => onChange(e.target.value)}>
            <option value="">{t('No project')}</option>
            {projectPaths(projects).map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}
        </Select>
    )
}

function CreateApp({ projectId: initial, projects, onClose }: { projectId: string; projects: Project[]; onClose: () => void }) {
    const { t } = useTranslation()
    const [name, setName] = useState('')
    const [projectId, setProjectId] = useState(initial)
    const create = useAction(() => api('POST', '/apps', { name, projectId }), onClose)
    const [fromGitHub, setFromGitHub] = useState(false)
    return (
        <Modal icon="plus-circle" title={t('Create app')} onClose={onClose}>
            <div role="tablist" className="tabs tabs-box">
                {[[false, t('Empty app'), 'cube'], [true, t('Import from GitHub'), 'github-logo']].map(([value, label, icon]) => (
                    <button key={String(value)} type="button" role="tab" aria-selected={fromGitHub === value}
                        className={`tab flex-1 gap-1.5 ${fromGitHub === value ? 'tab-active' : ''}`} onClick={() => setFromGitHub(value as boolean)}>
                        <Icon name={icon as string} />{label as string}
                    </button>
                ))}
            </div>
            {fromGitHub ? <ImportStack onClose={onClose} /> : <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); create.run() }}>
                <Field label={t('Name')} hint={t('Lower case letters, digits and hyphens. It becomes the subdomain.')}>
                    <Input autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="my-app" />
                </Field>
                <Field label={t('Project')}><ProjectSelect value={projectId} onChange={setProjectId} projects={projects} /></Field>
                <Button type="submit" icon="plus" className="w-full" disabled={!name || create.busy}>{t('Create')}</Button>
                <Status action={create} />
            </form>}
        </Modal>
    )
}

function ProjectForm({ project, projects, onClose }: { project: Partial<Project>; projects: Project[]; onClose: () => void }) {
    const { t } = useTranslation()
    const [name, setName] = useState(project.name ?? '')
    const [parentId, setParentId] = useState(project.parentId ?? '')
    const editing = !!project.id
    const save = useAction(() => {
        const body = { id: project.id ?? '', name, parentId, description: project.description ?? '' }
        return editing ? api('PUT', `/projects/${project.id}`, body) : api('POST', '/projects', body)
    }, onClose)
    return (
        <Modal icon="folder-plus" title={editing ? t('Rename project') : t('New project')} onClose={onClose}>
            <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); save.run() }}>
                <Field label={t('Name')}><Input autoFocus value={name} onChange={(e) => setName(e.target.value)} /></Field>
                {!editing && <Field label={t('Inside')}><ProjectSelect value={parentId} onChange={setParentId} projects={projects} /></Field>}
                <Button type="submit" icon="floppy-disk" className="w-full" disabled={!name.trim() || save.busy}>{editing ? t('Save') : t('Create')}</Button>
                <Status action={save} />
            </form>
        </Modal>
    )
}
