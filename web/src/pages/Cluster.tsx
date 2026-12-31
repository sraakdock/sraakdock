import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type Node, type Registry, type System } from '../api'
import { Button, Card, Field, Pill, Status, bytes, useAction, Input, Select, TextArea, Icon } from '../ui'

export default function Cluster() {
    return (
        <>
            <Nodes />
            <Registries />
        </>
    )
}

function Nodes() {
    const { t } = useTranslation()
    const nodes = useQuery({ queryKey: ['nodes'], queryFn: () => api<Node[]>('GET', '/nodes'), refetchInterval: 5000 })
    const blank = { host: '', port: 22, user: 'root', privateKey: '', role: 'worker' }
    const [form, setForm] = useState(blank)
    const add = useAction(() => api('POST', '/nodes', form), () => setForm(blank))
    const remove = useAction((id: string) => api('DELETE', `/nodes/${id}`))
    return (
        <>
            <Card icon="hard-drives" title={t('Servers')}>
                <div className="overflow-x-auto"><table className="table table-sm">
                    <thead><tr><th>{t('Name')}</th><th>{t('Role')}</th><th>{t('Address')}</th><th>{t('Resources')}</th><th>{t('State')}</th><th></th></tr></thead>
                    <tbody>
                        {nodes.data?.map((n) => (
                            <tr key={n.id}>
                                <td><Icon name="hard-drive" className="mr-2 opacity-60" />{n.hostname} {n.current && <Pill value={t('this server')} />}</td>
                                <td>{n.role}</td>
                                <td>{n.address}</td>
                                <td>{n.cpus} CPU · {bytes(n.memory)}</td>
                                <td><Pill value={n.state} /></td>
                                <td className="text-right">
                                    {!n.current && n.role === 'worker' && (
                                        <Button icon="trash" kind="ghost" onClick={() => confirm(t('Remove this server from the cluster?')) && remove.run(n.id)}>{t('Remove')}</Button>
                                    )}
                                </td>
                            </tr>
                        ))}
                    </tbody>
                </table></div>
                <Status action={remove} />
            </Card>
            <Card icon="plus-circle" title={t('Add a server')}>
                <p className="text-sm opacity-60">{t('The server needs Docker installed, and a push registry must be set. The SSH key is used once and not stored.')}</p>
                <div className="grid gap-3 sm:grid-cols-4">
                    <Field label={t('IP address')}><Input value={form.host} onChange={(e) => setForm({ ...form, host: e.target.value })} /></Field>
                    <Field label={t('SSH port')}><Input type="number" value={form.port} onChange={(e) => setForm({ ...form, port: Number(e.target.value) })} /></Field>
                    <Field label={t('SSH user')}><Input value={form.user} onChange={(e) => setForm({ ...form, user: e.target.value })} /></Field>
                    <Field label={t('Role')}>
                        <Select value={form.role} onChange={(e) => setForm({ ...form, role: e.target.value })}><option>worker</option><option>manager</option></Select>
                    </Field>
                </div>
                <Field label={t('SSH private key')}><TextArea rows={4} value={form.privateKey} onChange={(e) => setForm({ ...form, privateKey: e.target.value })} /></Field>
                <Button icon="plus" disabled={!form.host || !form.privateKey || add.busy} onClick={() => add.run()}>{t('Add server')}</Button>
                <Status action={add} done={t('Server added.')} />
            </Card>
        </>
    )
}

function Registries() {
    const { t } = useTranslation()
    const registries = useQuery({ queryKey: ['registries'], queryFn: () => api<Registry[]>('GET', '/registries') })
    const system = useQuery({ queryKey: ['system'], queryFn: () => api<System>('GET', '/system') })
    const blank = { domain: '', user: '', password: '', prefix: '' }
    const [form, setForm] = useState(blank)
    const add = useAction(() => api('POST', '/registries', form), () => setForm(blank))
    const remove = useAction((id: string) => api('DELETE', `/registries/${id}`))
    const choose = useAction((id: string) => api('PUT', '/registries/default', { id }))
    const enable = useAction(() => api('POST', '/registries/self'))
    const current = system.data?.defaultRegistry ?? ''
    return (
        <Card icon="package" title={t('Docker registries')} actions={!registries.data?.some((r) => r.selfHosted) &&
            <Button icon="database" kind="secondary" disabled={enable.busy} onClick={() => enable.run()}>{t('Enable self-hosted registry')}</Button>}>
            <Status action={enable} />
            <Field label={t('Push built images to')}>
                <Select value={current} onChange={(e) => choose.run(e.target.value)}>
                    <option value="">{t('Keep them on this server')}</option>
                    {registries.data?.map((r) => <option key={r.id} value={r.id}>{r.domain}</option>)}
                </Select>
            </Field>
            <Status action={choose} />
            <div className="overflow-x-auto"><table className="table table-sm">
                <tbody>
                    {registries.data?.map((r) => (
                        <tr key={r.id}>
                            <td><Icon name="package" className="mr-2 opacity-60" />{r.domain} {r.selfHosted && <Pill value={t('self-hosted')} />}</td>
                            <td>{r.user}</td>
                            <td>{r.prefix}</td>
                            <td className="text-right"><Button icon="trash" kind="ghost" onClick={() => confirm(t('Remove this registry?')) && remove.run(r.id)}>{t('Remove')}</Button></td>
                        </tr>
                    ))}
                </tbody>
            </table></div>
            <Status action={remove} />
            <div className="grid gap-2 sm:grid-cols-4">
                <Input placeholder={t('Host, e.g. ghcr.io')} value={form.domain} onChange={(e) => setForm({ ...form, domain: e.target.value })} />
                <Input placeholder={t('User name')} value={form.user} onChange={(e) => setForm({ ...form, user: e.target.value })} />
                <Input type="password" autoComplete="new-password" placeholder={t('Password')} value={form.password} onChange={(e) => setForm({ ...form, password: e.target.value })} />
                <Input placeholder={t('Image prefix (optional)')} value={form.prefix} onChange={(e) => setForm({ ...form, prefix: e.target.value })} />
            </div>
            <Button icon="plus" kind="secondary" disabled={!form.domain || !form.user || !form.password || add.busy} onClick={() => add.run()}>{t('Add registry')}</Button>
            <Status action={add} />
        </Card>
    )
}
