import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type System } from '../api'
import GitHubCard from './GitHub'
import Resources from './Resources'
import { Button, Card, Check, Field, Pill, Status, useAction, Input } from '../ui'

export default function SystemPage() {
    const system = useQuery({ queryKey: ['system'], queryFn: () => api<System>('GET', '/system') })
    if (!system.data) return null
    return (
        <>
            <Resources />
            <Domain system={system.data} />
            <GitHubCard />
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
    const redirect = useAction((enabled: boolean) => api('PUT', '/system/force-ssl', { enabled }))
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
            <Check label={t('Redirect dashboard HTTP to HTTPS')} checked={system.forceSsl} disabled={!system.dashboardSsl} onChange={(v) => redirect.run(v)} />
            <Status action={ssl} done={t('Certificate installed.')} />
            <Status action={redirect} />
        </Card>
    )
}
