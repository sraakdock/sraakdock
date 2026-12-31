import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type App } from '../../api'
import { Button, Card, Check, Field, Pill, Status, useAction, Input, Select, TextArea, Icon } from '../../ui'
import type { Draft } from '../AppPage'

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
        ...app.domains.map((d) => ({ ...d, fixed: false })),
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
                <p className="text-xs opacity-60">{t('Point the domain\'s DNS record to this server first.')}</p>
                <Status action={add} />
            </Card>

            <Card icon="signpost" title={t('Routing')}>
                <Field label={t('Container HTTP port')}>
                    <Input type="number" value={v.containerHttpPort} onChange={(e) => set({ containerHttpPort: Number(e.target.value) })} />
                </Field>
                <Check label={t('Redirect HTTP to HTTPS (on domains with a certificate)')} checked={v.forceSsl} onChange={(forceSsl) => set({ forceSsl })} />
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
                            <option value={302}>302</option><option value={301}>301</option>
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
