import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type Cleanup, type Disk, type Image, type System } from '../api'
import Resources from './Resources'
import { Button, Card, Check, Field, Pill, Rows, Status, bytes, useAction, Input, TextArea } from '../ui'

export default function SystemPage() {
    const system = useQuery({ queryKey: ['system'], queryFn: () => api<System>('GET', '/system') })
    if (!system.data) return null
    return (
        <>
            <Resources />
            <Domain system={system.data} />
            <DiskCard />
            <Nginx />
            <Certbot />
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

function DiskCard() {
    const { t } = useTranslation()
    const disk = useQuery({ queryKey: ['disk'], queryFn: () => api<Disk>('GET', '/system/disk') })
    const schedule = useQuery({ queryKey: ['cleanup'], queryFn: () => api<Cleanup>('GET', '/system/cleanup') })
    const [keep, setKeep] = useState(2)
    const images = useQuery({ queryKey: ['images', keep], queryFn: () => api<Image[]>('GET', `/system/images?keepLast=${keep}`) })
    const [edit, setEdit] = useState<Cleanup | null>(null)
    const value = edit ?? schedule.data ?? { enabled: false, cron: '', keepLast: 2 }
    const clean = useAction(() => api('POST', '/system/images/delete', { ids: images.data?.map((i) => i.id) ?? [], keepLast: keep }))
    const save = useAction(() => api('PUT', '/system/cleanup', value), () => setEdit(null))
    const used = disk.data ? disk.data.total - disk.data.free : 0
    return (
        <Card icon="hard-drive" title={t('Disk')}>
            {disk.data && (
                <>
                    <progress className={`progress w-full ${disk.data.level === 'ok' ? 'progress-primary' : 'progress-error'}`} value={used} max={disk.data.total} />
                    <p className="text-sm">{bytes(used)} / {bytes(disk.data.total)}</p>
                </>
            )}
            <Field label={t('Versions to keep per app')}><Input type="number" min={0} value={keep} onChange={(e) => setKeep(Number(e.target.value))} /></Field>
            {images.data?.map((i) => (
                <div key={i.id} className="flex justify-between text-sm"><span className="break-all">{i.tags.join(', ') || i.id.slice(7, 19)}</span><span>{bytes(i.size)}</span></div>
            ))}
            <Button kind="secondary" icon="broom" disabled={!images.data?.length || clean.busy} onClick={() => confirm(t('Delete all unused images?')) && clean.run()}>
                {t('Delete unused images')}
            </Button>
            <Status action={clean} />
            <div className="divider my-0" />
            <Check label={t('Clean up automatically')} checked={value.enabled} onChange={(enabled) => setEdit({ ...value, enabled, cron: value.cron || '0 3 * * *' })} />
            {value.enabled && (
                <div className="grid gap-3 sm:grid-cols-2">
                    <Field label={t('Schedule (cron, UTC)')}><Input value={value.cron} onChange={(e) => setEdit({ ...value, cron: e.target.value })} /></Field>
                    <Field label={t('Versions to keep per app')}><Input type="number" min={0} value={value.keepLast} onChange={(e) => setEdit({ ...value, keepLast: Number(e.target.value) })} /></Field>
                </div>
            )}
            {edit && <Button icon="floppy-disk" onClick={() => save.run()}>{t('Save schedule')}</Button>}
            <Status action={save} />
        </Card>
    )
}

type Templates = { base: string; root: string; defaultBase: string; defaultRoot: string }

function Nginx() {
    const { t } = useTranslation()
    const templates = useQuery({ queryKey: ['nginx'], queryFn: () => api<Templates>('GET', '/system/nginx') })
    const [edit, setEdit] = useState<{ base: string; root: string } | null>(null)
    const save = useAction(() => api('PUT', '/system/nginx', edit), () => setEdit(null))
    const d = templates.data
    return (
        <Card icon="file-code" title={t('Nginx templates')} actions={!edit && d &&
            <Button icon="pencil-simple" kind="secondary" onClick={() => setEdit({ base: d.base || d.defaultBase, root: d.root || d.defaultRoot })}>{t('Edit')}</Button>}>
            {edit && d && (
                <>
                    <Field label={t('Base (nginx.conf)')}><TextArea rows={14} value={edit.base} onChange={(e) => setEdit({ ...edit, base: e.target.value })} /></Field>
                    <Field label={t('Dashboard and default server')}><TextArea rows={14} value={edit.root} onChange={(e) => setEdit({ ...edit, root: e.target.value })} /></Field>
                    <div className="flex gap-2">
                        <Button icon="arrows-clockwise" onClick={() => save.run()}>{t('Save and reload')}</Button>
                        <Button icon="arrow-counter-clockwise" kind="secondary" onClick={() => setEdit({ base: d.defaultBase, root: d.defaultRoot })}>{t('Restore default')}</Button>
                        <Button icon="x" kind="ghost" onClick={() => setEdit(null)}>{t('Cancel')}</Button>
                    </div>
                </>
            )}
            <Status action={save} done={t('Saved.')} />
        </Card>
    )
}

type CertConfig = { rules: { domain: string; command: string }[]; image: string; defaultImage?: string }

function Certbot() {
    const { t } = useTranslation()
    const config = useQuery({ queryKey: ['certbot'], queryFn: () => api<CertConfig>('GET', '/system/certbot') })
    const [edit, setEdit] = useState<CertConfig | null>(null)
    const value = edit ?? config.data
    const save = useAction(() => api('PUT', '/system/certbot', { rules: value!.rules, image: value!.image }), () => setEdit(null))
    if (!value) return null
    return (
        <Card icon="certificate" title={t('Certificate commands (DNS challenge, wildcards)')}>
            <p className="text-sm opacity-60">{t('Override the certbot command for a domain and its subdomains. ${domainName} and ${subdomain} are replaced.')}</p>
            <Rows items={value.rules} onChange={(rules) => setEdit({ ...value, rules })} blank={{ domain: '*', command: '' }} add={t('Add rule')}
                render={(r, patch) => (
                    <>
                        <Input className="sm:max-w-48" value={r.domain} onChange={(e) => patch({ domain: e.target.value })} />
                        <Input value={r.command} placeholder="certbot certonly --dns-… -d ${domainName} --cert-name ${domainName}" onChange={(e) => patch({ command: e.target.value })} />
                    </>
                )} />
            <Field label={t('Certbot image (for DNS plugins)')}>
                <Input value={value.image} placeholder={value.defaultImage} onChange={(e) => setEdit({ ...value, image: e.target.value })} />
            </Field>
            {edit && <Button icon="floppy-disk" onClick={() => save.run()}>{t('Save')}</Button>}
            <Status action={save} />
        </Card>
    )
}
