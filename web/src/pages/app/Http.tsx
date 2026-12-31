import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type App, type Node } from '../../api'
import { Button, Card, Check, Field, Pill, Status, useAction, Input, Select, TextArea, Icon } from '../../ui'
import type { Draft } from '../AppPage'
import DynamicDomains from './DynamicDomains'

export default function Http({ app, draft }: { app: App; draft: Draft }) {
    const { t } = useTranslation()
    const { value: v, set } = draft
    const [domain, setDomain] = useState('')
    const add = useAction(() => api('POST', `/apps/${app.name}/domains`, { domain }), () => setDomain(''))
    const remove = useAction((d: string) => api('DELETE', `/apps/${app.name}/domains/${d}`))
    const ssl = useAction((d: string) => api('POST', `/apps/${app.name}/ssl`, { domain: d }))
    const templates = useQuery({ queryKey: ['nginx'], queryFn: () => api<{ defaultApp: string }>('GET', '/system/nginx') })
    const all = [
        ...(app.defaultDomain ? [{ domain: app.defaultDomain, ssl: app.subdomainSsl, fixed: true }] : []),
        ...app.domains.filter((d) => !d.dynamic).map((d) => ({ ...d, fixed: false })),
    ]
    return (
        <>
            <Card icon="globe" title={t('Domains')}>
                <div className="overflow-x-auto"><table className="table table-sm">
                    <tbody>
                        {all.map((d) => (
                            <tr key={d.domain}>
                                <td><a target="_blank" rel="noreferrer" href={`${d.ssl ? 'https' : 'http'}://${d.domain}`} className="flex items-center gap-2"><Icon name="globe" className="opacity-60" />{d.domain}</a></td>
                                <td>{d.ssl && <Pill value="HTTPS" />}</td>
                                <td className="text-right">
                                    {!d.ssl && <Button icon="lock-simple" kind="secondary" disabled={ssl.busy} onClick={() => ssl.run(d.domain)}>{t('Enable HTTPS')}</Button>}
                                    {!d.fixed && <Button icon="trash" kind="ghost" onClick={() => confirm(t('Remove this domain?')) && remove.run(d.domain)}>{t('Remove')}</Button>}
                                </td>
                            </tr>
                        ))}
                    </tbody>
                </table></div>
                <Status action={ssl} done={t('Certificate installed.')} />
                <Status action={remove} />
                <div className="flex gap-2">
                    <Input value={domain} onChange={(e) => setDomain(e.target.value)} placeholder="www.example.com" />
                    <Button icon="plus" kind="secondary" disabled={!domain || add.busy} onClick={() => add.run()}>{t('Add domain')}</Button>
                </div>
                <DnsRecord domain={domain.trim().toLowerCase()} />
                <Status action={add} />
            </Card>

            <DynamicDomains app={app} draft={draft} />

            <Card icon="signpost" title={t('Routing')}>
                <PortField app={app} value={v.containerHttpPort} onChange={(containerHttpPort) => set({ containerHttpPort })} />
                <Check label={t('WebSocket support')} checked={v.websocket} onChange={(websocket) => set({ websocket })} />
                <div className="grid gap-3 sm:grid-cols-2">
                    <Field label={t('Redirect all domains to')}>
                        <Select value={v.redirectDomain} onChange={(e) => set({ redirectDomain: e.target.value })}>
                            <option value="">{t('No redirect')}</option>
                            {all.map((d) => <option key={d.domain}>{d.domain}</option>)}
                        </Select>
                    </Field>
                    <Field label={t('Redirect status')}>
                        <Select value={v.redirectCode} onChange={(e) => set({ redirectCode: Number(e.target.value) })}>
                            <option value={302}>{`302 (${t('temporary')})`}</option><option value={301}>{`301 (${t('permanent')})`}</option>
                        </Select>
                    </Field>
                </div>
            </Card>

            <Card icon="lock-key" title={t('Password protection')}>
                <Check label={t('Require a user name and password')} checked={!!v.basicAuth}
                    onChange={(on) => set({ basicAuth: on ? { user: '', password: '' } : null })} />
                {v.basicAuth && (
                    <div className="grid gap-3 sm:grid-cols-2">
                        <Input placeholder={t('User name')} value={v.basicAuth.user} onChange={(e) => set({ basicAuth: { ...v.basicAuth!, user: e.target.value } })} />
                        <Input type="password" autoComplete="new-password" placeholder={app.basicAuth ? t('unchanged') : t('Password')} value={v.basicAuth.password}
                            onChange={(e) => set({ basicAuth: { ...v.basicAuth!, password: e.target.value } })} />
                    </div>
                )}
            </Card>

            <Card icon="file-code" title={t('Custom nginx config')} actions={v.nginxTemplate
                ? <Button icon="arrow-counter-clockwise" kind="ghost" onClick={() => set({ nginxTemplate: '' })}>{t('Restore default')}</Button>
                : <Button icon="pencil-simple" kind="secondary" onClick={() => set({ nginxTemplate: templates.data?.defaultApp ?? '' })}>{t('Customise')}</Button>}>
                {v.nginxTemplate
                    ? <TextArea rows={18} value={v.nginxTemplate} onChange={(e) => set({ nginxTemplate: e.target.value })} />
                    : <p className="text-sm opacity-60">{t('Using the built-in template.')}</p>}
            </Card>
        </>
    )
}

/** The port input, offering the exposed ports while it has focus. */
function PortField({ app, value, onChange }: { app: App; value: number; onChange: (port: number) => void }) {
    const { t } = useTranslation()
    const [focused, setFocused] = useState(false)
    const exposed = useQuery({
        queryKey: ['ports', app.name, app.deployedVersion],
        queryFn: () => api<{ ports: number[] }>('GET', `/apps/${app.name}/ports`),
    })
    const ports = exposed.data?.ports ?? []
    return (
        // Focus may move from the input to a suggestion without closing them.
        <div className="space-y-2" onFocus={() => setFocused(true)}
            onBlur={(e) => !e.currentTarget.contains(e.relatedTarget) && setFocused(false)}>
            <Field label={t('Container HTTP port')}>
                <Input type="number" value={value} onChange={(e) => onChange(Number(e.target.value))} />
            </Field>
            {focused && ports.length > 0 && (
                <div className="flex flex-wrap items-center gap-2">
                    <span className="text-xs opacity-60">{t('Exposed ports:')}</span>
                    {ports.map((p) => (
                        // Pressing must not take focus away first: Safari does not focus buttons.
                        <button key={p} type="button" className={`btn btn-sm font-mono ${p === value ? 'btn-primary' : ''}`}
                            onPointerDown={(e) => e.preventDefault()} onMouseDown={(e) => e.preventDefault()} onClick={() => onChange(p)}>{p}</button>
                    ))}
                </div>
            )}
        </div>
    )
}

/** The record to create before adding a domain. */
function DnsRecord({ domain }: { domain: string }) {
    const { t } = useTranslation()
    const nodes = useQuery({ queryKey: ['nodes'], queryFn: () => api<Node[]>('GET', '/nodes') })
    // The proxy runs on the server that runs sraakdock.
    const address = nodes.data?.find((n) => n.current)?.address ?? ''
    const rows = [
        { label: t('Type'), value: address.includes(':') ? 'AAAA' : 'A' },
        { label: t('Name'), value: domain, blank: 'www.example.com' },
        { label: t('Value'), value: address, blank: '…' },
    ]
    return (
        <div className="space-y-2 rounded-box border border-base-300 p-3">
            <p className="text-xs opacity-70">{t('Add this DNS record at your domain provider before adding the domain:')}</p>
            <dl className="space-y-1">
                {rows.map((r) => (
                    <div key={r.label} className="flex items-center gap-2">
                        <dt className="w-12 shrink-0 text-xs opacity-60">{r.label}</dt>
                        <dd className={`min-w-0 flex-1 font-mono text-sm break-all ${r.value ? '' : 'opacity-40'}`}>{r.value || r.blank}</dd>
                        <CopyButton value={r.value} label={`${t('Copy')} ${r.label}`} />
                    </div>
                ))}
            </dl>
            <p className="text-xs opacity-60">{t('Some providers want only the part of the name before your domain, such as www, or @ for the domain itself.')}</p>
        </div>
    )
}

function CopyButton({ value, label }: { value: string; label: string }) {
    // Remembers what was copied, so the tick goes away when the value changes.
    const [copied, setCopied] = useState('')
    return (
        <button type="button" className="btn btn-ghost btn-sm btn-square" aria-label={label} title={label} disabled={!value}
            onClick={() => navigator.clipboard.writeText(value).then(() => setCopied(value))}>
            <Icon name={value && copied === value ? 'check' : 'copy'} className="text-base" />
        </button>
    )
}
