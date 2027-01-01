import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type AppMetrics, type Runtime } from '../../api'
import { TimeChart, type Line } from '../../chart'
import { Alert, Card, Pill, Input, Terminal, bytes } from '../../ui'
import { Tile, ceiling, percent, rate } from '../Resources'

/** Another service whose logs sit beside the main one's. */
export type LogSource = { label: string; path: string; name: string }

type Instance = { id: string; slot: number; state: string; live: boolean; time: string }
type Output = { logs: string; instances: Instance[]; stopped: boolean }

/** path is the API path of an app or a database server. */
export default function Monitor({ path, name, instances, others = [] }: { path: string; name: string; instances: number; others?: LogSource[] }) {
    const { t } = useTranslation()
    const [search, setSearch] = useState('')
    const runtime = useQuery({ queryKey: ['runtime', path], queryFn: () => api<Runtime>('GET', `${path}/runtime`), refetchInterval: 4000 })
    return (
        <>
            <Stats path={path} instances={instances} />
            <Logs sources={[{ label: t('Main'), path: `${path}/logs`, name }, ...others]} search={search} onSearch={setSearch} />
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

function Logs({ sources, search, onSearch }: { sources: LogSource[]; search: string; onSearch: (v: string) => void }) {
    const { t } = useTranslation()
    const [selected, setSelected] = useState(sources[0].path)
    // A replica or PgBouncer may be removed while its tab is open.
    const source = sources.find((s) => s.path === selected) ?? sources[0]
    // Empty means every live instance. A choice belongs to the tab it was made on.
    const [picked, setPicked] = useState({ path: '', id: '' })
    const instance = picked.path === source.path ? picked.id : ''
    const logs = useQuery({
        queryKey: ['logs', source.path, instance],
        queryFn: () => api<Output>('GET', instance ? `${source.path}?instance=${instance}` : source.path),
        refetchInterval: 4000,
        // Keeps the list of instances in place while another one loads.
        placeholderData: (previous, query) => (query?.queryKey[1] === source.path ? previous : undefined),
    })
    const instances = logs.data?.instances ?? []
    // An instance may age out of the history while it is selected.
    const shown = instances.some((i) => i.id === instance) ? instance : ''
    const describe = (i: Instance) => [
        `${t('Instance')} ${i.slot}`,
        i.state !== 'running' && i.state,
        !i.live && new Date(i.time).toLocaleTimeString(),
    ].filter(Boolean).join(' · ')
    const lines = (logs.data?.logs ?? '').split('\n').filter((l) => l.toLowerCase().includes(search.toLowerCase()))
    return (
        <Card icon="scroll" title={t('Logs')} actions={<Input placeholder={t('Search')} value={search} onChange={(e) => onSearch(e.target.value)} />}>
            {sources.length > 1 && (
                <div role="tablist" className="tabs tabs-border">
                    {sources.map((s) => (
                        <button key={s.path} type="button" role="tab" aria-selected={s === source} onClick={() => setSelected(s.path)}
                            className={`tab px-3 whitespace-nowrap ${s === source ? 'tab-active' : ''}`}>{s.label}</button>
                    ))}
                </div>
            )}
            {instances.length > 1 && (
                <select aria-label={t('Instance')} className="select select-sm w-full sm:w-auto" value={shown}
                    onChange={(e) => setPicked({ path: source.path, id: e.target.value })}>
                    <option value="">{t('All live instances')}</option>
                    {[true, false].map((live) => instances.some((i) => i.live === live) && (
                        <optgroup key={String(live)} label={live ? t('Live') : t('Previous')}>
                            {instances.filter((i) => i.live === live).map((i) => <option key={i.id} value={i.id}>{describe(i)}</option>)}
                        </optgroup>
                    ))}
                </select>
            )}
            {logs.error && <Alert>{logs.error.message}</Alert>}
            {!shown && logs.data?.stopped && <p className="text-sm opacity-70">{t('No live output yet. Showing the last stopped instance.')}</p>}
            {/* The key makes each view start at its newest line. */}
            <Terminal key={`${source.path} ${shown}`} follow title={`logs ${source.name}`}>{lines.join('\n') || t('No output.')}</Terminal>
        </Card>
    )
}

function Stats({ path, instances }: { path: string; instances: number }) {
    const { t } = useTranslation()
    const metrics = useQuery({ queryKey: ['metrics-of', path], queryFn: () => api<AppMetrics>('GET', `${path}/metrics`), refetchInterval: 2000 })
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
                    {instances > 0 && <span className="loading loading-spinner loading-xs" />}
                    {instances > 0 ? t('Waiting for the first readings...') : t('No instances are running.')}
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
