import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type App, type Build } from '../../api'
import { Button, Card, Check, Field, Pill, Status, useAction, Input, TextArea, Terminal } from '../../ui'
import type { Draft } from '../AppPage'
import { useGitHub } from '../GitHub'
import GitHubDeploy from './GitHubDeploy'

export default function Deploy({ app, draft }: { app: App; draft: Draft }) {
    const { t } = useTranslation()
    const github = useGitHub()
    const [chosen, setMethod] = useState<string>()
    const method = chosen ?? (app.git ? (app.git.github ? 'github' : 'git') : github.data?.connected ? 'github' : 'git')
    const [content, setContent] = useState('')
    const [open, setOpen] = useState<number | null>(null)
    const builds = useQuery({ queryKey: ['builds', app.name], queryFn: () => api<Build[]>('GET', `/apps/${app.name}/builds`), refetchInterval: 3000 })
    const deploy = useAction(async () => {
        const build = await api<Build>('POST', `/apps/${app.name}/deploy`, { type: method, content: method === 'git' ? '' : content })
        setOpen(build.version)
    })
    const rollback = useAction((version: number) => api('POST', `/apps/${app.name}/rollback`, { version }))

    const methods = [['github', 'GitHub', 'github-logo'], ['git', t('Git repository'), 'git-branch'], ['image', t('Docker image'), 'package']]
    const ready = method === 'git' ? !!app.git && !app.git.github : !!content.trim()

    return (
        <>
            <Card icon="rocket-launch" title={t('Deploy')}>
                <div className="join join-vertical sm:join-horizontal">
                    {methods.map(([id, label, icon]) => (
                        <Button key={id} icon={icon} className="join-item" kind={method === id ? 'primary' : 'secondary'} onClick={() => setMethod(id)}>{label}</Button>
                    ))}
                </div>
                {method === 'image' && <Input value={content} onChange={(e) => setContent(e.target.value)} placeholder="nginx:alpine" />}
                {method === 'github' && <GitHubDeploy app={app} draft={draft} onBuild={setOpen} />}
                {method === 'git' && <GitForm app={app} draft={draft} />}
                {method !== 'github' && (
                    <Button icon="rocket-launch" disabled={!ready || deploy.busy} onClick={() => deploy.run()}>{method === 'git' ? t('Build now') : t('Deploy')}</Button>
                )}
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
                {open !== null && <BuildLog key={open} app={app.name} version={open} />}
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
    return <Terminal follow title={`build ${app} v${version}`}>{log.data?.log || '…'}</Terminal>
}

function GitForm({ app, draft }: { app: App; draft: Draft }) {
    const { t } = useTranslation()
    // A repository connected through GitHub is edited under its own method.
    const current = draft.value.git
    const git = current && !current.github ? current : { repo: '', branch: 'main', user: '', password: '', sshKey: '' }
    const set = (patch: Partial<typeof git>) => draft.set({ git: { ...git, ...patch, github: false } })
    const webhook = app.git && !app.git.github && `${location.origin}/api/v1/webhooks/${app.name}?token=${app.git.webhookToken}`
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
