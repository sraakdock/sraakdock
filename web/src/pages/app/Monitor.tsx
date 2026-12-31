import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type App, type AppMetrics, type Runtime } from '../../api'
import { TimeChart, type Line } from '../../chart'
import { Alert, Card, Pill, Input, Terminal, bytes } from '../../ui'
import { Tile, ceiling, percent, rate } from '../Resources'

export default function Monitor({ app }: { app: App }) {
    const { t } = useTranslation()
    const [search, setSearch] = useState('')
    const runtime = useQuery({ queryKey: ['runtime', app.name], queryFn: () => api<Runtime>('GET', `/apps/${app.name}/runtime`), refetchInterval: 4000 })
    const logs = useQuery({ queryKey: ['logs', app.name], queryFn: () => api<{ logs: string }>('GET', `/apps/${app.name}/logs`), refetchInterval: 4000 })
    const lines = (logs.data?.logs ?? '').split('\n').filter((l) => l.toLowerCase().includes(search.toLowerCase()))
    return (
        <>
            <Stats app={app} />
            <Card icon="scroll" title={t('App logs')} actions={<Input placeholder={t('Search')} value={search} onChange={(e) => setSearch(e.target.value)} />}>
                {logs.error && <Alert>{logs.error.message}</Alert>}
                <Terminal follow title={`logs ${app.name}`}>{lines.join('\n') || t('No output.')}</Terminal>
            </Card>
            <Card icon="stack" title={t('Instances')}>
                {runtime.data && <p className="text-sm">{runtime.data.running} / {runtime.data.desired} {t('running')}</p>}
                <div className="overflow-x-auto"><table className="table table-sm">
                    <thead><tr><th>{t('State')}</th><th>{t('Message')}</th><th>{t('When')}</th></tr></thead>
                    <tbody>
                        {runtime.data?.tasks.map((task) => (
                            <tr key={task.id}>
                                <td><Pill value={task.state} /></td>
                                <td>{task.error || task.message}</td>
                                <td>{new Date(task.time).toLocaleString()}</td>
                            </tr>
                        ))}
                    </tbody>
                </table></div>
            </Card>
        </>
    )
}

function Stats({ app }: { app: App }) {
    const { t } = useTranslation()
    const metrics = useQuery({ queryKey: ['app-metrics', app.name], queryFn: () => api<AppMetrics>('GET', `/apps/${app.name}/metrics`), refetchInterval: 2000 })
    const series = metrics.data?.series ?? []
    const now = series[series.length - 1]
    const times = series.map((s) => s.time)
    const line = (name: string, color: number, values: number[]): Line => ({ name, color: `var(--chart-${color})`, values })
    const cpu = line(t('CPU'), 1, series.map((s) => s.cpu))
    const memory = line(t('Memory'), 1, series.map((s) => s.memUsed))
    const network = [line(t('Received'), 1, series.map((s) => s.rx)), line(t('Sent'), 2, series.map((s) => s.tx))]
    const disk = [line(t('Read'), 1, series.map((s) => s.read)), line(t('Written'), 2, series.map((s) => s.write))]
    const top = (lines: Line[]) => ceiling(lines.flatMap((l) => l.values))

    return (
        <Card icon="pulse" title={t('Resources')}>
            {metrics.error && <Alert>{metrics.error.message}</Alert>}
            {!now ? (
                <p className="flex items-center gap-2 text-sm opacity-60">
                    {app.instanceCount > 0 && <span className="loading loading-spinner loading-xs" />}
                    {app.instanceCount > 0 ? t('Waiting for the first readings...') : t('No instances are running.')}
                </p>
            ) : (
                <div className="grid gap-3 sm:grid-cols-2">
                    <Tile icon="cpu" title={t('CPU')} value={percent(now.cpu)} detail={`${now.pids} ${t('processes')}`}>
                        <TimeChart label={t('CPU')} times={times} max={Math.ceil(Math.max(100, ...cpu.values) / 100) * 100} format={percent} lines={[cpu]} />
                    </Tile>
                    <Tile icon="memory" title={t('Memory')} value={bytes(now.memUsed)} detail={now.memLimit ? `${t('limit')} ${bytes(now.memLimit)}` : t('no limit')}>
                        <TimeChart label={t('Memory')} times={times} max={top([memory])} format={bytes} lines={[memory]} />
                    </Tile>
                    <Tile icon="arrows-down-up" title={t('Network')} value={`↓ ${rate(now.rx)}`} detail={`↑ ${rate(now.tx)}`}>
                        <Legend lines={network} />
                        <TimeChart label={t('Network')} times={times} max={top(network)} format={rate} lines={network} />
                    </Tile>
                    <Tile icon="hard-drive" title={t('Disk I/O')} value={`R ${rate(now.read)}`} detail={`W ${rate(now.write)}`}>
                        <Legend lines={disk} />
                        <TimeChart label={t('Disk I/O')} times={times} max={top(disk)} format={rate} lines={disk} />
                    </Tile>
                </div>
            )}
        </Card>
    )
}

function Legend({ lines }: { lines: Line[] }) {
    return (
        <div className="flex gap-3 text-xs">
            {lines.map((l) => (
                <span key={l.name} className="flex items-center gap-1.5"><span className="h-0.5 w-3" style={{ background: l.color }} />{l.name}</span>
            ))}
        </div>
    )
}
