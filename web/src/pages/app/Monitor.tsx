import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type App, type Runtime } from '../../api'
import { Alert, Card, Pill, Input, Terminal } from '../../ui'

export default function Monitor({ app }: { app: App }) {
    const { t } = useTranslation()
    const [search, setSearch] = useState('')
    const runtime = useQuery({ queryKey: ['runtime', app.name], queryFn: () => api<Runtime>('GET', `/apps/${app.name}/runtime`), refetchInterval: 4000 })
    const logs = useQuery({ queryKey: ['logs', app.name], queryFn: () => api<{ logs: string }>('GET', `/apps/${app.name}/logs`), refetchInterval: 4000 })
    const lines = (logs.data?.logs ?? '').split('\n').filter((l) => l.toLowerCase().includes(search.toLowerCase()))
    return (
        <>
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
            <Card icon="scroll" title={t('App logs')} actions={<Input placeholder={t('Search')} value={search} onChange={(e) => setSearch(e.target.value)} />}>
                {logs.error && <Alert>{logs.error.message}</Alert>}
                <Terminal title={`logs ${app.name}`}>{lines.join('\n') || t('No output.')}</Terminal>
            </Card>
        </>
    )
}
