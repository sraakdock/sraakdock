import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useSearchParams } from 'react-router-dom'
import { api, type GitHubManifest, type GitHubStatus } from '../api'
import { Alert, Button, Card, Field, Icon, Input, Status, useAction } from '../ui'

export const useGitHub = () => useQuery({ queryKey: ['github'], queryFn: () => api<GitHubStatus>('GET', '/github') })

/** GitHub registers an app from a form the browser posts to it. */
function submit({ url, manifest }: GitHubManifest) {
    const form = document.createElement('form')
    form.method = 'post'
    form.action = url
    const field = document.createElement('input')
    field.type = 'hidden'
    field.name = 'manifest'
    field.value = manifest
    form.append(field)
    document.body.append(form)
    form.submit()
}

export default function GitHubCard() {
    const { t } = useTranslation()
    const [params] = useSearchParams()
    const status = useGitHub()
    const [organization, setOrganization] = useState('')
    const connect = useAction(async () => submit(await api<GitHubManifest>('POST', '/github/manifest', { organization })))
    const disconnect = useAction(() => api('DELETE', '/github'))
    const g = status.data
    if (!g) return null
    return (
        <Card icon="github-logo" title="GitHub">
            {params.get('github') === 'failed' && !g.connected && <Alert>{t('GitHub could not be connected. Try again.')}</Alert>}
            {g.connected ? (
                <>
                    <p className="text-sm">{t('Connected as')} <a className="link link-primary font-mono" href={g.url} target="_blank" rel="noreferrer">{g.name}</a> ({g.owner})</p>
                    <div className="flex flex-wrap gap-2">
                        <a className="btn btn-sm btn-primary" href={g.installUrl}><Icon name="plus" />{t('Choose repositories')}</a>
                        <Button icon="x" kind="ghost" disabled={disconnect.busy}
                            onClick={() => confirm(t('Disconnect GitHub? Apps deployed from it stop updating.')) && disconnect.run()}>{t('Disconnect')}</Button>
                    </div>
                </>
            ) : !g.ready ? (
                <p className="text-sm opacity-60">{t('Enable HTTPS on the dashboard first.')}</p>
            ) : (
                <>
                    <Field label={t('Organization (optional)')} hint={t('Leave empty to connect your personal account.')}>
                        <Input value={organization} onChange={(e) => setOrganization(e.target.value)} />
                    </Field>
                    <Button icon="github-logo" disabled={connect.busy} onClick={() => connect.run()}>{t('Connect GitHub')}</Button>
                </>
            )}
            <Status action={connect} />
            <Status action={disconnect} />
        </Card>
    )
}
