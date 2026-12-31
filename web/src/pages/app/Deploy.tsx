import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type App, type Build } from '../../api'
import { Button, Card, Check, Field, Pill, Status, useAction, Input, TextArea, Terminal } from '../../ui'
import type { Draft } from '../AppPage'

export default function Deploy({ app, draft }: { app: App; draft: Draft }) {
    const { t } = useTranslation()
    const [method, setMethod] = useState(app.git ? 'git' : 'archive')
    const [content, setContent] = useState('')
    const [file, setFile] = useState<File | null>(null)
    const [open, setOpen] = useState<number | null>(null)
    const builds = useQuery({ queryKey: ['builds', app.name], queryFn: () => api<Build[]>('GET', `/apps/${app.name}/builds`), refetchInterval: 3000 })
    const deploy = useAction(async () => {
        let body: unknown = { type: method, content: method === 'git' ? '' : content }
        if (method === 'archive') {
            const form = new FormData()
            form.append('file', file!)
            body = form
        }
        const build = await api<Build>('POST', `/apps/${app.name}/deploy`, body)
        setOpen(build.version)
    })
    const rollback = useAction((version: number) => api('POST', `/apps/${app.name}/rollback`, { version }))

    const methods = [
        ['archive', t('Upload tarball'), 'upload-simple'], ['git', t('Git repository'), 'git-branch'], ['image', t('Docker image'), 'package'],
        ['dockerfile', 'Dockerfile', 'file-code'], ['definition', 'captain-definition', 'brackets-curly'],
    ]
    const placeholders: Record<string, string> = {
        dockerfile: 'FROM nginx:alpine',
        definition: '{ "schemaVersion": 2, "dockerfileLines": ["FROM nginx:alpine"] }',
    }
    const ready = method === 'archive' ? !!file : method === 'git' ? !!app.git : !!content.trim()

    return (
        <>
            <Card icon="rocket-launch" title={t('Deploy')}>
                <div className="join join-vertical sm:join-horizontal">
                    {methods.map(([id, label, icon]) => (
                        <Button key={id} icon={icon} className="join-item" kind={method === id ? 'primary' : 'secondary'} onClick={() => { setMethod(id); setContent('') }}>{label}</Button>
                    ))}
                </div>
                {method === 'archive' && (
                    <Field label={t('A .tar or .tar.gz with a Dockerfile or captain-definition')}>
                        <Input type="file" accept=".tar,.gz,.tgz" onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
                    </Field>
                )}
                {method === 'image' && <Input value={content} onChange={(e) => setContent(e.target.value)} placeholder="nginx:alpine" />}
                {(method === 'dockerfile' || method === 'definition') && (
                    <TextArea rows={8} value={content} onChange={(e) => setContent(e.target.value)} placeholder={placeholders[method]} />
                )}
                {method === 'git' && <GitForm app={app} draft={draft} />}
                <Button icon="rocket-launch" disabled={!ready || deploy.busy} onClick={() => deploy.run()}>{method === 'git' ? t('Build now') : t('Deploy')}</Button>
                <Status action={deploy} />
            </Card>

            <Card icon="clock-counter-clockwise" title={t('Versions')}>
                <div className="overflow-x-auto"><table className="table table-sm">
                    <thead><tr><th>{t('Version')}</th><th>{t('Status')}</th><th>{t('Source')}</th><th>{t('Created')}</th><th></th></tr></thead>
                    <tbody>
                        {builds.data?.map((b) => (
                            <tr key={b.id}>
                                <td>v{b.version} {b.version === app.deployedVersion && <Pill value="deployed" />}</td>
                                <td><Pill value={b.status} /></td>
                                <td>{b.sourceType} <span className="text-xs opacity-60">{b.gitHash.slice(0, 8)}</span></td>
                                <td>{new Date(b.createdAt).toLocaleString()}</td>
                                <td className="text-right">
                                    <Button icon="scroll" kind="ghost" onClick={() => setOpen(open === b.version ? null : b.version)}>{t('Log')}</Button>
                                    {b.status === 'success' && b.version !== app.deployedVersion && (
                                        <Button icon="arrow-counter-clockwise" kind="secondary" disabled={rollback.busy} onClick={() => rollback.run(b.version)}>{t('Roll back')}</Button>
                                    )}
                                </td>
                            </tr>
                        ))}
                    </tbody>
                </table></div>
                <Status action={rollback} />
                {open !== null && <BuildLog app={app.name} version={open} />}
            </Card>

            <Token app={app} />
        </>
    )
}

function BuildLog({ app, version }: { app: string; version: number }) {
    const log = useQuery({
        queryKey: ['build', app, version],
        queryFn: () => api<{ build: Build; log: string }>('GET', `/apps/${app}/builds/${version}`),
        refetchInterval: (q) => (['queued', 'building'].includes(q.state.data?.build.status ?? 'queued') ? 1500 : false),
    })
    return <Terminal title={`build ${app} v${version}`}>{log.data?.log || '…'}</Terminal>
}

function GitForm({ app, draft }: { app: App; draft: Draft }) {
    const { t } = useTranslation()
    const git = draft.value.git ?? { repo: '', branch: 'main', user: '', password: '', sshKey: '' }
    const set = (patch: Partial<typeof git>) => draft.set({ git: { ...git, ...patch } })
    const webhook = app.git && `${location.origin}/api/v1/webhooks/${app.name}?token=${app.git.webhookToken}`
    return (
        <div className="space-y-3">
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('Repository URL')} hint="https://… / git@host:owner/repo.git">
                    <Input value={git.repo} onChange={(e) => set({ repo: e.target.value })} />
                </Field>
                <Field label={t('Branch')}><Input value={git.branch} onChange={(e) => set({ branch: e.target.value })} /></Field>
                <Field label={t('User name (HTTPS)')}><Input value={git.user} onChange={(e) => set({ user: e.target.value })} /></Field>
                <Field label={t('Password or access token (HTTPS)')}>
                    <Input type="password" autoComplete="new-password" value={git.password} placeholder={app.git?.hasPassword ? t('saved') : ''}
                        onChange={(e) => set({ password: e.target.value })} />
                </Field>
            </div>
            <Field label={t('SSH private key')}>
                <TextArea rows={3} value={git.sshKey} placeholder={app.git?.hasSshKey ? t('saved') : ''} onChange={(e) => set({ sshKey: e.target.value })} />
            </Field>
            {webhook && (
                <Field label={t('Push webhook')} hint={t('Add this URL to your repository to deploy on every push.')}>
                    <Input readOnly value={webhook} onFocus={(e) => e.target.select()} />
                </Field>
            )}
        </div>
    )
}

function Token({ app }: { app: App }) {
    const { t } = useTranslation()
    const toggle = useAction((enabled: boolean) => api('PUT', `/apps/${app.name}/token`, { enabled }))
    return (
        <Card icon="key" title={t('Deploy token')}>
            <p className="text-sm opacity-60">{t('Lets CI deploy this app without the admin password.')}</p>
            <Check label={t('Enabled')} checked={!!app.deployToken} disabled={toggle.busy} onChange={(v) => toggle.run(v)} />
            {app.deployToken && (
                <>
                    <Input readOnly value={app.deployToken} onFocus={(e) => e.target.select()} />
                    <Terminal title="shell">{`$ tar czf app.tgz . && curl -H "X-Sraakdock-App-Token: ${app.deployToken}" \\\n  -F file=@app.tgz ${location.origin}/api/v1/apps/${app.name}/deploy`}</Terminal>
                </>
            )}
            <Status action={toggle} />
        </Card>
    )
}
