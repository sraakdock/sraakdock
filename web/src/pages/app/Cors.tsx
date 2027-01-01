import { useTranslation } from 'react-i18next'
import type { Draft } from '../AppPage'
import { Check, Field, Icon, Input, TextArea } from '../../ui'

const METHODS = ['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS']
const OFF = { enabled: false, origins: [] as string[], methods: METHODS, headers: [] as string[], exposedHeaders: [] as string[], credentials: false, maxAge: 600 }

export default function Cors({ draft }: { draft: Draft }) {
    const { t } = useTranslation()
    const cors = draft.value.cors ?? OFF
    const set = (patch: Partial<typeof OFF>) => draft.set({ cors: { ...cors, ...patch } })
    return (
        <details className="collapse-arrow collapse border border-base-300 bg-base-100">
            <summary className="collapse-title flex items-center gap-2 p-4 pr-12 text-sm font-semibold">
                <Icon name="arrows-left-right" className="text-lg text-primary" />CORS
                {cors.enabled && <span className="badge badge-primary badge-xs">{t('on')}</span>}
            </summary>
            <div className="collapse-content space-y-3">
                <Check label={t('Allow requests from other origins')} checked={cors.enabled} onChange={(enabled) => set({ enabled })} />
                {cors.enabled && (
                    <>
                        <Field label={t('Allowed origins')} hint={t('One per line, such as https://a.com or https://*.a.com. Use * for any.')}>
                            <TextArea rows={3} value={cors.origins.join('\n')} onChange={(e) => set({ origins: e.target.value.split('\n') })} />
                        </Field>
                        <div className="space-y-1">
                            <span className="text-xs font-medium opacity-80">{t('Methods')}</span>
                            <div className="flex flex-wrap gap-2">
                                {METHODS.map((m) => {
                                    const on = cors.methods.includes(m)
                                    return (
                                        <button key={m} type="button" aria-pressed={on} className={`btn btn-xs font-mono ${on ? 'btn-primary' : ''}`}
                                            onClick={() => set({ methods: on ? cors.methods.filter((x) => x !== m) : [...cors.methods, m] })}>{m}</button>
                                    )
                                })}
                            </div>
                        </div>
                        <Field label={t('Allowed request headers')} hint={t('Separated by commas. Empty allows any.')}>
                            <Input value={cors.headers.join(',')} onChange={(e) => set({ headers: e.target.value.split(',') })} placeholder="Authorization, Content-Type" />
                        </Field>
                        <Field label={t('Headers pages may read')} hint={t('Separated by commas.')}>
                            <Input value={cors.exposedHeaders.join(',')} onChange={(e) => set({ exposedHeaders: e.target.value.split(',') })} />
                        </Field>
                        <Field label={t('Preflight cache (seconds)')}>
                            <Input type="number" min={0} max={86400} value={cors.maxAge} onChange={(e) => set({ maxAge: Number(e.target.value) })} />
                        </Field>
                        <Check label={t('Allow cookies and credentials')} checked={cors.credentials} onChange={(credentials) => set({ credentials })} />
                    </>
                )}
            </div>
        </details>
    )
}
