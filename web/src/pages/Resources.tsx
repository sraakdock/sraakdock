import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type Metrics } from '../api'
import { TimeChart } from '../chart'
import { Alert, Card, Icon, Select, bytes } from '../ui'

export const rate = (n: number) => (n >= 1 << 20 ? `${(n / (1 << 20)).toFixed(1)} MB/s` : `${(n / 1024).toFixed(n < 10240 ? 1 : 0)} KB/s`)
export const percent = (n: number) => `${n.toFixed(n < 10 ? 1 : 0)}%`
const share = (used: number, total: number) => (total ? (100 * used) / total : 0)

/** A round number above the largest value, for a chart's ceiling. */
export function ceiling(values: number[]) {
    const top = Math.max(10 * 1024, ...values)
    const unit = 2 ** Math.floor(Math.log2(top))
    return Math.ceil((top * 1.1) / unit) * unit
}

export default function Resources() {
    const { t } = useTranslation()
    const [node, setNode] = useState('')
    const metrics = useQuery({
        queryKey: ['metrics', node],
        queryFn: () => api<Metrics>('GET', `/system/metrics?node=${node}`),
        refetchInterval: 2000,
        placeholderData: keepPreviousData,
    })
    const nodes = metrics.data?.nodes ?? []
    const series = metrics.data?.series ?? []
    const now = series[series.length - 1]
    const online = nodes.filter((n) => n.online).length
    const times = series.map((s) => s.time)
    const down = { name: t('Received'), color: 'var(--chart-1)', values: series.map((s) => s.rx) }
    const up = { name: t('Sent'), color: 'var(--chart-2)', values: series.map((s) => s.tx) }
    const chosen = nodes.find((n) => n.id === node)

    return (
        <Card icon="pulse" title={t('Resources')} actions={
            <Select aria-label={t('Server')} value={node} onChange={(e) => setNode(e.target.value)}>
                <option value="">{t('All servers')}</option>
                {nodes.map((n) => <option key={n.id} value={n.id}>{n.hostname} ({n.role})</option>)}
            </Select>
        }>
            {metrics.error && <Alert>{metrics.error.message}</Alert>}
            {!node && online < nodes.length && now && (
                <Alert kind="warning">{t('Some servers are not reporting and are left out of the totals.')} ({online}/{nodes.length})</Alert>
            )}
            {!now ? (
                <p className="flex items-center gap-2 text-sm opacity-60">
                    <span className="loading loading-spinner loading-xs" />
                    {chosen && !chosen.online ? t('This server is not reporting.') : t('Waiting for the first readings...')}
                </p>
            ) : (
                <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
                    <Tile icon="cpu" title={t('CPU')} value={percent(now.cpu)} detail={`${now.cores} ${t('cores')}`}>
                        <TimeChart label={t('CPU')} times={times} max={100} format={percent}
                            lines={[{ name: t('CPU'), color: 'var(--chart-1)', values: series.map((s) => s.cpu) }]} />
                    </Tile>
                    <Tile icon="memory" title={t('Memory')} value={percent(share(now.memUsed, now.memTotal))} detail={`${bytes(now.memUsed)} / ${bytes(now.memTotal)}`}>
                        <TimeChart label={t('Memory')} times={times} max={100} format={percent}
                            lines={[{ name: t('Memory'), color: 'var(--chart-1)', values: series.map((s) => share(s.memUsed, s.memTotal)) }]} />
                    </Tile>
                    <Tile icon="arrows-down-up" title={t('Network')} value={`↓ ${rate(now.rx)}`} detail={`↑ ${rate(now.tx)}`}>
                        <div className="flex flex-wrap gap-x-3 text-xs">
                            {[down, up].map((l) => (
                                <span key={l.name} className="flex items-center gap-1.5"><span className="h-0.5 w-3" style={{ background: l.color }} />{l.name}</span>
                            ))}
                        </div>
                        <TimeChart label={t('Network')} times={times} max={ceiling([...down.values, ...up.values])} format={rate} lines={[down, up]} />
                    </Tile>
                    <Tile icon="hard-drive" title={t('Disk')} value={percent(share(now.diskUsed, now.diskTotal))} detail={`${bytes(now.diskUsed)} / ${bytes(now.diskTotal)}`}>
                        <progress className="progress progress-primary h-3 w-full" value={now.diskUsed} max={now.diskTotal} aria-label={t('Disk')} />
                        <p className="text-xs opacity-60">{bytes(now.diskTotal - now.diskUsed)} {t('free')}</p>
                    </Tile>
                </div>
            )}
            {!node && nodes.length > 1 && (
                <div className="overflow-x-auto"><table className="table table-sm">
                    <thead><tr><th>{t('Server')}</th><th>{t('CPU')}</th><th>{t('Memory')}</th><th>{t('Disk')}</th><th>{t('Network')}</th></tr></thead>
                    <tbody className="font-mono text-xs">
                        {nodes.map((n) => (
                            <tr key={n.id} className="hover:bg-base-200 cursor-pointer" onClick={() => setNode(n.id)}>
                                <td><button type="button" className="link link-primary">{n.hostname}</button></td>
                                {n.latest ? (
                                    <>
                                        <td>{percent(n.latest.cpu)}</td>
                                        <td>{percent(share(n.latest.memUsed, n.latest.memTotal))}</td>
                                        <td>{percent(share(n.latest.diskUsed, n.latest.diskTotal))}</td>
                                        <td className="whitespace-nowrap">↓ {rate(n.latest.rx)} ↑ {rate(n.latest.tx)}</td>
                                    </>
                                ) : <td colSpan={4} className="opacity-60">{t('not reporting')}</td>}
                            </tr>
                        ))}
                    </tbody>
                </table></div>
            )}
        </Card>
    )
}

export function Tile({ icon, title, value, detail, children }: { icon: string; title: string; value: string; detail: string; children: ReactNode }) {
    return (
        <div className="min-w-0 rounded-box border border-base-300 p-2 sm:p-3">
            <div className="flex items-center gap-1.5 text-xs opacity-70"><Icon name={icon} className="text-base" />{title}</div>
            <div className="flex flex-wrap items-baseline justify-between gap-x-2">
                <span className="font-mono text-lg font-bold whitespace-nowrap sm:text-2xl">{value}</span>
                <span className="font-mono text-xs opacity-60">{detail}</span>
            </div>
            <div className="mt-2 space-y-1">{children}</div>
        </div>
    )
}
