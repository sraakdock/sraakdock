import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api, type App, type DynamicStatus } from '../../api'
import { Alert, Button, Card, Check, Field, Input, Pill, Status, useAction, Icon } from '../../ui'
import type { Draft } from '../AppPage'

export default function DynamicDomains({ app, draft }: { app: App; draft: Draft }) {
    const { t } = useTranslation()
    const queries = useQueryClient()
    const v = draft.value.dynamicDomains
    const saved = app.dynamicDomains
    const change = (patch: Partial<typeof v>) => draft.set({ dynamicDomains: { ...v, ...patch } })
    const status = useQuery({
        queryKey: ['dynamic', app.name], enabled: saved.enabled, refetchInterval: 4000,
        queryFn: () => api<DynamicStatus>('GET', `/apps/${app.name}/dynamic-domains`),
    })
    const fetchNow = useAction(async () => {
        queries.setQueryData(['dynamic', app.name], await api<DynamicStatus>('POST', `/apps/${app.name}/dynamic-domains/fetch`))
    })
    const unsaved = v.enabled !== saved.enabled || v.path !== saved.path || v.interval !== saved.interval
    const s = saved.enabled ? status.data : undefined

    return (
        <Card icon="arrows-clockwise" title={t('Dynamic domains')}>
            <Check label={t('Dynamic domains')} checked={v.enabled}
                onChange={(enabled) => change({ enabled, path: v.path || '/domains', interval: v.interval || '10m' })} />
            {v.enabled && (
                <>
                    <div className="grid gap-3 sm:grid-cols-2">
                        <Field label={t('URL path')}>
                            <Input value={v.path} onChange={(e) => change({ path: e.target.value.trim() })} placeholder="/domains" />
                        </Field>
                        <Field label={t('Fetch every (60s, 10m, 1h, 1d)')}>
                            <Input value={v.interval} onChange={(e) => change({ interval: e.target.value.trim() })} placeholder="10m" />
                        </Field>
                    </div>
                    <p className="text-xs opacity-60">{t('The app returns a JSON array, such as ["shop.example.com"]. Point each domain to this server.')}</p>
                </>
            )}
            {v.enabled && saved.enabled && (
                <>
                    <div className="flex flex-wrap items-center gap-3">
                        <Button icon="arrows-clockwise" kind="secondary" disabled={fetchNow.busy || unsaved} onClick={() => fetchNow.run()}>{t('Fetch now')}</Button>
                        {s?.lastFetch && <span className="text-xs opacity-60">{t('Last fetched')} {new Date(s.lastFetch).toLocaleTimeString()}</span>}
                    </div>
                    <Status action={fetchNow} />
                    {s?.error && <Alert>{s.error}</Alert>}
                    {s && s.domains.length > 0 ? (
                        <div className="overflow-x-auto"><table className="table table-sm">
                            <tbody>
                                {s.domains.map((d) => (
                                    <tr key={d.domain}>
                                        <td><Pill value={d.ssl ? 'HTTPS' : t('pending')} /></td>
                                        <td><a target="_blank" rel="noreferrer" href={`${d.ssl ? 'https' : 'http'}://${d.domain}`} className="flex items-center gap-2"><Icon name="globe" className="opacity-60" />{d.domain}</a></td>
                                        <td className="text-xs opacity-60">{d.error}</td>
                                    </tr>
                                ))}
                            </tbody>
                        </table></div>
                    ) : s?.lastFetch && <p className="text-sm opacity-60">{t('The list is empty.')}</p>}
                </>
            )}
        </Card>
    )
}
