import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type System, type Update } from '../api'
import GitHubCard from './GitHub'
import Resources from './Resources'
import { Alert, Button, Card, Check, CopyButton, Field, Pill, Status, useAction, Input, PageTitle } from '../ui'

export default function SystemPage() {
    const { t } = useTranslation()
    const system = useQuery({ queryKey: ['system'], queryFn: () => api<System>('GET', '/system') })
    if (!system.data) return null
    return (
        <>
            <PageTitle>{t('System')}</PageTitle>
            <Resources />
            <Domain system={system.data} />
            <GitHubCard />
            <Updates />
        </>
    )
}

function Domain({ system }: { system: System }) {
    const { t } = useTranslation()
    const [root, setRoot] = useState(system.rootDomain)
    const [dash, setDash] = useState(system.dashboardDomain)
    const [force, setForce] = useState(false)
    const [email, setEmail] = useState(system.email)
    const save = useAction(() => api('PUT', '/system/domain', { rootDomain: root, dashboardDomain: dash, force }))
    const ssl = useAction(() => api('POST', '/system/ssl', { email }))
    return (
        <Card icon="globe" title={t('Domain and HTTPS')} actions={<Pill value={`v${system.version}`} />}>
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('Root domain')} hint={t('Apps are served at app-name.root-domain. Point a wildcard DNS record here.')}>
                    <Input value={root} onChange={(e) => setRoot(e.target.value)} />
                </Field>
                <Field label={t('Dashboard domain')}><Input value={dash} onChange={(e) => setDash(e.target.value)} /></Field>
            </div>
            <Check label={t('Force: skip the DNS check and drop existing certificates from subdomains')} checked={force} onChange={setForce} />
            <Button icon="floppy-disk" kind="secondary" disabled={!root || save.busy} onClick={() => save.run()}>{t('Save domain')}</Button>
            <Status action={save} done={t('Saved.')} />
            <div className="divider my-0" />
            <Field label={t('Email for Let\'s Encrypt')}><Input type="email" value={email} onChange={(e) => setEmail(e.target.value)} /></Field>
            <div className="flex items-center gap-3">
                <Button icon="certificate" disabled={!system.dashboardDomain || ssl.busy} onClick={() => ssl.run()}>
                    {system.dashboardSsl ? t('Renew dashboard certificate') : t('Enable dashboard HTTPS')}
                </Button>
                {system.acmeStaging && <Pill value={t('test certificates')} />}
            </div>
            <Status action={ssl} done={t('Certificate installed.')} />
        </Card>
    )
}

function Updates() {
    const { t } = useTranslation()
    // Only asks when the button is pressed.
    const check = useQuery({ queryKey: ['update'], queryFn: () => api<Update>('GET', '/system/update'), enabled: false, retry: false })
    const u = check.data
    const command = './scripts/upgrade.sh'
    const describe = (r: Update['latest']) => [r.commit.slice(0, 7), r.date && new Date(r.date).toLocaleString()].filter(Boolean).join(' · ')
    return (
        <Card icon="arrows-clockwise" title={t('Updates')}>
            <Button icon="magnifying-glass" kind="secondary" disabled={check.isFetching} onClick={() => check.refetch()}>{t('Check for updates')}</Button>
            {check.error && <Alert>{check.error.message}</Alert>}
            {u && !check.isFetching && (
                <>
                    <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
                        <dt className="opacity-60">{t('Installed')}</dt><dd className="font-mono">{u.current.commit ? describe(u.current) : t('unknown')}</dd>
                        <dt className="opacity-60">{t('Latest')}</dt><dd className="font-mono">{describe(u.latest)}</dd>
                    </dl>
                    {u.available ? <Alert kind="warning">{t('An update is available.')}</Alert>
                        : u.current.commit ? <Alert kind="success">{t('You are up to date.')}</Alert>
                        : <Alert kind="warning">{t('This build does not record its version. Upgrade once to start comparing.')}</Alert>}
                    {(u.available || !u.current.commit) && (
                        <div className="flex items-center gap-2">
                            <code className="rounded-field bg-base-200 px-2 py-1 text-sm">{command}</code>
                            <CopyButton value={command} label={t('Copy')} />
                        </div>
                    )}
                </>
            )}
        </Card>
    )
}
