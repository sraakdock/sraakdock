import { useEffect, useState, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { api, setToken } from '../api'
import { Alert, Button, Card, CopyButton, Field, Input, Status, useAction } from '../ui'

export type SetupState = { needed: boolean; url: string }

// The code arrives in the fragment of the installer's link, which is never sent
// to a server. It is kept for this tab only, and removed from the address.
function linkCode() {
    const code = new URLSearchParams(location.hash.slice(1)).get('setup')
    if (code) {
        sessionStorage.setItem('sraakdock-setup', code)
        history.replaceState(null, '', location.pathname)
    }
    return sessionStorage.getItem('sraakdock-setup') ?? ''
}

export default function Setup({ state }: { state: SetupState }) {
    const [fromLink] = useState(linkCode)
    const [code, setCode] = useState(fromLink)
    const { t } = useTranslation()
    const codeField = !fromLink && (
        <Field label={t('Setup code')} hint={t('It is in the link the installer printed.')}>
            <Input value={code} onChange={(e) => setCode(e.target.value)} required />
        </Field>
    )
    let step
    if (!state.url) step = <Domains code={code} codeField={codeField} />
    else if (location.protocol === 'https:') step = <Password code={code} codeField={codeField} />
    else step = <Moving url={state.url} code={code} />

    return (
        <div className="mx-auto max-w-lg space-y-4 px-4 py-10">
            <div className="flex flex-col items-center gap-2">
                <img src="/favicon.svg" alt="" className="size-20" />
                <h1 className="text-2xl font-bold">sraak<span className="text-primary">dock</span></h1>
            </div>
            {step}
        </div>
    )
}

function Domains({ code, codeField }: { code: string; codeField: ReactNode }) {
    const { t } = useTranslation()
    const [root, setRoot] = useState('')
    const [dashboard, setDashboard] = useState('')
    const [email, setEmail] = useState('')
    const [url, setUrl] = useState('')
    const setup = useAction(async () => {
        const res = await api<{ url: string }>('POST', '/setup/domains', { code, rootDomain: root, dashboardDomain: dashboard, email })
        setUrl(res.url)
    })
    if (url) return <Moving url={url} code={code} />

    const domain = root.trim().toLowerCase()
    const panel = dashboard.trim().toLowerCase() || (domain && `dock.${domain}`)
    // This page is opened by the server's address, which is what DNS must name.
    const ip = /^[\d.]+$/.test(location.hostname) ? location.hostname : ''
    const names = domain ? [...new Set([`*.${domain}`, ...(panel.endsWith(`.${domain}`) ? [] : [panel])])] : []
    const submit = (e: FormEvent) => {
        e.preventDefault()
        setup.run()
    }
    return (
        <Card icon="globe" title={t('Choose your domains')}>
            <form onSubmit={submit} className="space-y-3">
                {codeField}
                <Field label={t('Root domain')} hint={t('Apps are served at app-name.root-domain.')}>
                    <Input autoFocus placeholder="example.com" value={root} onChange={(e) => setRoot(e.target.value)} required />
                </Field>
                <Field label={t('Dashboard domain')}>
                    <Input placeholder={domain ? `dock.${domain}` : 'dock.example.com'} value={dashboard} onChange={(e) => setDashboard(e.target.value)} />
                </Field>
                <Field label={t("Email for Let's Encrypt (optional)")}>
                    <Input type="email" value={email} onChange={(e) => setEmail(e.target.value)} />
                </Field>
                {names.length > 0 && (
                    <div className="space-y-2 rounded-box border border-base-300 p-3">
                        <p className="text-xs opacity-70">{t('Add these DNS records at your domain provider:')}</p>
                        {names.map((name) => (
                            <dl key={name} className="space-y-1 border-t border-base-300 pt-2">
                                {[[t('Type'), 'A'], [t('Name'), name], [t('Value'), ip]].map(([label, value]) => (
                                    <div key={label} className="flex items-center gap-2">
                                        <dt className="w-12 shrink-0 text-xs opacity-60">{label}</dt>
                                        <dd className="min-w-0 flex-1 font-mono text-sm break-all">{value || t('server IP')}</dd>
                                        <CopyButton value={value} label={`${t('Copy')} ${label}`} />
                                    </div>
                                ))}
                            </dl>
                        ))}
                    </div>
                )}
                <Button type="submit" icon="check-circle" className="w-full" disabled={setup.busy || !domain || !code}>{t('Check DNS and continue')}</Button>
                <Status action={setup} />
            </form>
        </Card>
    )
}

// The dashboard restarts to close this port, so the move waits for it.
function Moving({ url, code }: { url: string; code: string }) {
    const { t } = useTranslation()
    const [left, setLeft] = useState(20)
    const target = code ? `${url}/#setup=${encodeURIComponent(code)}` : url
    useEffect(() => {
        if (left <= 0) {
            location.href = target
            return
        }
        const timer = setTimeout(() => setLeft(left - 1), 1000)
        return () => clearTimeout(timer)
    }, [left, target])
    return (
        <Card icon="lock-key" title={t('HTTPS is ready')}>
            <Alert kind="success">{t('sraakdock is restarting on its new address.')}</Alert>
            <p className="text-sm">{t('Moving there in')} {Math.max(left, 0)}s</p>
            <a className="btn btn-primary btn-sm w-full" href={target}>{url}</a>
        </Card>
    )
}

function Password({ code, codeField }: { code: string; codeField: ReactNode }) {
    const { t } = useTranslation()
    const [password, setPassword] = useState('')
    const [again, setAgain] = useState('')
    const save = useAction(async () => {
        const res = await api<{ token: string }>('POST', '/setup/password', { code, password })
        sessionStorage.removeItem('sraakdock-setup')
        setToken(res.token)
    })
    const differs = again !== '' && again !== password
    const submit = (e: FormEvent) => {
        e.preventDefault()
        if (password === again) save.run()
    }
    return (
        <Card icon="lock-key" title={t('Set the admin password')}>
            <form onSubmit={submit} className="space-y-3">
                {codeField}
                <Field label={t('Password')} hint={t('At least 8 characters.')}>
                    <Input type="password" autoComplete="new-password" autoFocus minLength={8} value={password} onChange={(e) => setPassword(e.target.value)} required />
                </Field>
                <Field label={t('Repeat password')}>
                    <Input type="password" autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} required />
                </Field>
                {differs && <Alert>{t('The passwords do not match.')}</Alert>}
                <Button type="submit" icon="check-circle" className="w-full" disabled={save.busy || password.length < 8 || password !== again || !code}>{t('Set password')}</Button>
                <Status action={save} />
            </form>
        </Card>
    )
}
