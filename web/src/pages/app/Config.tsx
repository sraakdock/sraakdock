import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api, type App, type Node } from '../../api'
import { Card, Check, Field, Rows, Input, Select, TextArea } from '../../ui'
import type { Draft } from '../AppPage'
import { projectPaths, useProjects } from '../Apps'

export default function Config({ app, draft }: { app: App; draft: Draft }) {
    const { t } = useTranslation()
    const { value: v, set } = draft
    const nodes = useQuery({ queryKey: ['nodes'], queryFn: () => api<Node[]>('GET', '/nodes') })
    const projects = useProjects()
    return (
        <>
            <Card icon="info" title={t('General')}>
                <Field label={t('Description')}><Input value={v.description} onChange={(e) => set({ description: e.target.value })} /></Field>
                <div className="grid gap-3 sm:grid-cols-2">
                    <Field label={t('Project')}>
                        <Select value={v.projectId} onChange={(e) => set({ projectId: e.target.value })}>
                            <option value="">{t('No project')}</option>
                            {projectPaths(projects.data ?? []).map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}
                        </Select>
                    </Field>
                    <Field label={t('Tags')} hint={t('Separated by spaces')}>
                        <Input defaultValue={v.tags.join(' ')} onBlur={(e) => {
                            const tags = e.target.value.split(/\s+/).filter(Boolean)
                            if (tags.join(' ') !== v.tags.join(' ')) set({ tags })
                        }} />
                    </Field>
                    <Field label={t('Instances')}>
                        <Input type="number" min={0} max={app.persistent ? 1 : 100} value={v.instanceCount} onChange={(e) => set({ instanceCount: Number(e.target.value) })} />
                    </Field>
                    <Field label={t('Server')}>
                        <Select value={v.nodeId} onChange={(e) => set({ nodeId: e.target.value })}>
                            {!app.persistent && <option value="">{t('Any server')}</option>}
                            {nodes.data?.map((n) => <option key={n.id} value={n.id}>{n.hostname}</option>)}
                        </Select>
                    </Field>
                </div>
                <Check label={t('Internal only (not reachable over HTTP)')} checked={v.notExposed} onChange={(notExposed) => set({ notExposed })} />
            </Card>

            <Card icon="brackets-curly" title={t('Environment variables')}>
                <Rows items={v.envVars} onChange={(envVars) => set({ envVars })} blank={{ key: '', value: '', secret: false }} add={t('Add variable')}
                    render={(e, patch) => {
                        // A saved secret can be replaced but not read or turned back into a plain variable.
                        const saved = !!e.secret && app.envVars.some((x) => x.secret && x.key === e.key)
                        return (
                            <>
                                <Input placeholder="KEY" value={e.key} onChange={(x) => patch({ key: x.target.value })} />
                                <Input type={e.secret ? 'password' : 'text'} autoComplete={e.secret ? 'new-password' : 'off'}
                                    placeholder={saved ? t('unchanged') : t('value')} value={e.value} onChange={(x) => patch({ value: x.target.value })} />
                                <Check label={t('Secret')} checked={!!e.secret} disabled={saved} onChange={(secret) => patch({ secret })} />
                            </>
                        )
                    }} />
                <div className="divider my-0" />
                <Check label={t('Use env in build')} checked={v.envInBuild} onChange={(envInBuild) => set({ envInBuild })} />
            </Card>

            <Card icon="database" title={t('Persistent volumes')}>
                {!app.persistent ? (
                    <p className="text-sm opacity-60">{t('Volumes are available for apps created with persistent data.')}</p>
                ) : (
                    <Rows items={v.volumes} onChange={(volumes) => set({ volumes })} blank={{ containerPath: '', volumeName: '', hostPath: '' }} add={t('Add volume')}
                        render={(m, patch) => (
                            <>
                                <Input placeholder={t('Path in container')} value={m.containerPath} onChange={(x) => patch({ containerPath: x.target.value })} />
                                <Input placeholder={t('Volume name')} value={m.volumeName ?? ''} onChange={(x) => patch({ volumeName: x.target.value })} />
                                <Input placeholder={t('or host path')} value={m.hostPath ?? ''} onChange={(x) => patch({ hostPath: x.target.value })} />
                            </>
                        )} />
                )}
            </Card>

            <Card icon="plugs" title={t('Port mapping')}>
                <Rows items={v.ports} onChange={(ports) => set({ ports })} blank={{ containerPort: 0, hostPort: 0, protocol: 'tcp', publishMode: 'ingress' }} add={t('Add port')}
                    render={(p, patch) => (
                        <>
                            <Input type="number" placeholder={t('Server port')} value={p.hostPort || ''} onChange={(x) => patch({ hostPort: Number(x.target.value) })} />
                            <Input type="number" placeholder={t('Container port')} value={p.containerPort || ''} onChange={(x) => patch({ containerPort: Number(x.target.value) })} />
                            <Select value={p.protocol} onChange={(x) => patch({ protocol: x.target.value })}><option>tcp</option><option>udp</option></Select>
                            <Select value={p.publishMode} onChange={(x) => patch({ publishMode: x.target.value })}><option>ingress</option><option>host</option></Select>
                        </>
                    )} />
            </Card>

            <Card icon="wrench" title={t('Advanced')}>
                <Field label={t('Service override (YAML)')} hint={t('Merged into the Docker service spec, for example resource limits or capabilities.')}>
                    <TextArea rows={6} value={v.serviceOverride} onChange={(e) => set({ serviceOverride: e.target.value })}
                        placeholder={'TaskTemplate:\n  Resources:\n    Limits:\n      MemoryBytes: 268435456'} />
                </Field>
            </Card>
        </>
    )
}
