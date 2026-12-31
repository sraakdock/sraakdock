import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { api, type App, type Build, type GitHubRepo } from '../../api'
import { Alert, Button, Field, Input, Select, Status, useAction } from '../../ui'
import type { Draft } from '../AppPage'
import { useGitHub } from '../GitHub'

const cloneUrl = (fullName: string) => `https://github.com/${fullName}.git`

export default function GitHubDeploy({ app, draft, onBuild }: { app: App; draft: Draft; onBuild: (version: number) => void }) {
    const { t } = useTranslation()
    const status = useGitHub()
    const connected = !!status.data?.connected
    const repos = useQuery({ queryKey: ['github-repos'], queryFn: () => api<GitHubRepo[]>('GET', '/github/repos'), enabled: connected })
    const saved = app.git?.github ? app.git : null
    const [picked, setPicked] = useState<string>()
    const [typed, setTyped] = useState<string>()
    const repo = picked ?? saved?.repo.replace('https://github.com/', '').replace(/\.git$/, '') ?? ''
    const branch = typed ?? saved?.branch ?? ''
    const deploy = useAction(async () => {
        const git = { repo: cloneUrl(repo), branch, user: '', password: '', sshKey: '', github: true }
        await api('PUT', `/apps/${app.name}`, { ...draft.value, git })
        draft.reset()
        const build = await api<Build>('POST', `/apps/${app.name}/deploy`, { type: 'git', content: '' })
        onBuild(build.version)
    })

    if (!status.data) return null
    if (!connected) {
        return <p className="text-sm">{t('GitHub is not connected.')} <Link className="link link-primary" to="/system">{t('Connect it on the System page.')}</Link></p>
    }
    return (
        <div className="space-y-3">
            {repos.error && <Alert>{repos.error.message}</Alert>}
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('Repository')}>
                    <Select value={repo} onChange={(e) => { setPicked(e.target.value); setTyped(repos.data?.find((r) => r.fullName === e.target.value)?.defaultBranch) }}>
                        <option value="">{repos.isLoading ? t('Loading...') : t('Pick a repository')}</option>
                        {repo && !repos.data?.some((r) => r.fullName === repo) && <option>{repo}</option>}
                        {repos.data?.map((r) => <option key={r.fullName} value={r.fullName}>{r.fullName}</option>)}
                    </Select>
                </Field>
                <Field label={t('Branch')}><Input value={branch} onChange={(e) => setTyped(e.target.value)} /></Field>
            </div>
            <a className="link link-primary text-sm" href={status.data.installUrl}>{t('Add more repositories')}</a>
            <p className="text-xs opacity-60">{t('Every push to this branch deploys the app.')}</p>
            <Button icon="rocket-launch" disabled={!repo || !branch || deploy.busy} onClick={() => deploy.run()}>{t('Deploy')}</Button>
            <Status action={deploy} />
        </div>
    )
}
