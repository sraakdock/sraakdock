import { useQuery } from '@tanstack/react-query'
import { Fragment, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, type Node, type Registry, type RegistryStorage, type System } from '../api'
import { Alert, Button, Card, Check, Field, Modal, Pill, Status, Terminal, bytes, useAction, Input, Select, TextArea, Icon, PageTitle } from '../ui'

export default function Cluster() {
    const { t } = useTranslation()
    return (
        <>
            <PageTitle>{t('Cluster')}</PageTitle>
            <Nodes />
            <Registries />
        </>
    )
}

function Nodes() {
    const { t } = useTranslation()
    const nodes = useQuery({ queryKey: ['nodes'], queryFn: () => api<Node[]>('GET', '/nodes'), refetchInterval: 5000 })
    const remove = useAction((id: string) => api('DELETE', `/nodes/${id}`))
    const [adding, setAdding] = useState(false)
    const byName = (a: Node, b: Node) => a.hostname.localeCompare(b.hostname)
    const managers = (nodes.data ?? []).filter((n) => n.role === 'manager').sort(byName)
    const workers = (nodes.data ?? []).filter((n) => n.role !== 'manager').sort(byName)
    return (
        <Card icon="share-network" title={t('Servers')} actions={<Button icon="plus" onClick={() => setAdding(true)}>{t('Add server')}</Button>}>
            {nodes.error && <Alert>{nodes.error.message}</Alert>}
            <div className="flex flex-wrap gap-4 text-xs opacity-70">
                <span className="flex items-center gap-1.5"><Icon name="crown-simple" className="text-primary" />{t('Manager: runs the cluster')}</span>
                <span className="flex items-center gap-1.5"><Icon name="hard-drive" />{t('Worker: runs apps')}</span>
            </div>
            <Topology managers={managers} workers={workers}
                onRemove={(n) => confirm(`${t('Remove this server from the cluster?')} ${n.hostname}`) && remove.run(n.id)} />
            <Status action={remove} />
            {adding && <AddServer onClose={() => setAdding(false)} />}
        </Card>
    )
}

/** Managers on top, linked to each other, with every worker hanging below them. */
function Topology({ managers, workers, onRemove }: { managers: Node[]; workers: Node[]; onRemove: (n: Node) => void }) {
    const line = 'absolute border-primary/50'
    return (
        <div className="overflow-x-auto py-2">
            <div className="mx-auto flex w-full flex-col items-center sm:w-max">
                <div className="flex w-full flex-col items-center sm:w-auto sm:flex-row">
                    {managers.map((n, i) => (
                        <Fragment key={n.id}>
                            {i > 0 && <div className="h-5 border-l-2 border-primary/50 sm:h-0 sm:w-8 sm:border-t-2 sm:border-l-0" />}
                            <NodeCard node={n} />
                        </Fragment>
                    ))}
                </div>
                {workers.length > 0 && (
                    <>
                        <div className="h-6 border-l-2 border-primary/50" />
                        <ul className="flex w-full flex-col items-center sm:w-auto sm:flex-row sm:items-start">
                            {workers.map((n, i) => (
                                <li key={n.id} className="relative flex w-full justify-center pt-4 sm:w-auto sm:px-3 sm:pt-6">
                                    {/* Stacked on phones: a short link from the card above. */}
                                    <span className={`${line} top-0 left-1/2 h-4 border-l-2 sm:h-6`} />
                                    {/* Side by side: the bar joining this worker to its neighbours. */}
                                    <span className={`${line} top-0 hidden border-t-2 sm:block ${i === 0 ? 'left-1/2' : 'left-0'} ${i === workers.length - 1 ? 'right-1/2' : 'right-0'}`} />
                                    <NodeCard node={n} onRemove={n.current ? undefined : () => onRemove(n)} />
                                </li>
                            ))}
                        </ul>
                    </>
                )}
            </div>
        </div>
    )
}

function NodeCard({ node: n, onRemove }: { node: Node; onRemove?: () => void }) {
    const { t } = useTranslation()
    const manager = n.role === 'manager'
    const ready = n.state === 'ready'
    return (
        <div className={`w-full max-w-64 rounded-box border-2 p-3 sm:w-60 ${manager ? 'border-primary bg-primary/10' : 'border-base-300 bg-base-200'}`}>
            <div className="flex items-center justify-between gap-2">
                <span className={`badge badge-sm gap-1 ${manager ? 'badge-primary' : 'badge-outline'}`}>
                    <Icon name={manager ? 'crown-simple' : 'hard-drive'} />{manager ? t('Manager') : t('Worker')}
                </span>
                <span className="flex items-center gap-1.5 text-xs">
                    <span className={`status ${ready ? 'status-success' : 'status-error'}`} />{n.state}
                </span>
            </div>
            <div className="mt-2 font-mono text-lg font-bold">{n.address}</div>
            <div className="truncate font-mono text-xs opacity-80" title={n.hostname}>{n.hostname}</div>
            <div className="mt-1 text-xs opacity-60">{n.cpus} CPU · {bytes(n.memory)} · Docker {n.engine}</div>
            <div className="mt-2 flex min-h-8 flex-wrap items-center gap-1">
                {n.current && <Pill value={t('this server')} />}
                {n.leader && <Pill value={t('leader')} />}
                {!manager && onRemove && <Button kind="ghost" icon="trash" className="ml-auto" onClick={onRemove}>{t('Remove')}</Button>}
            </div>
        </div>
    )
}

function AddServer({ onClose }: { onClose: () => void }) {
    const { t } = useTranslation()
    const [form, setForm] = useState({ host: '', port: 22, user: 'root', privateKey: '', role: 'worker' })
    const [ownKey, setOwnKey] = useState(false)
    const [copied, setCopied] = useState(false)
    const system = useQuery({ queryKey: ['system'], queryFn: () => api<System>('GET', '/system') })
    const key = useQuery({ queryKey: ['node-key'], queryFn: () => api<{ publicKey: string }>('GET', '/nodes/key') })
    const add = useAction(() => api('POST', '/nodes', { ...form, privateKey: ownKey ? form.privateKey : '' }), onClose)
    const command = key.data ? `mkdir -p ~/.ssh && echo '${key.data.publicKey}' >> ~/.ssh/authorized_keys` : '…'
    const ready = !!form.host && (ownKey ? !!form.privateKey : !!key.data)
    return (
        <Modal icon="plus-circle" title={t('Add a server')} onClose={onClose}>
            <p className="text-sm opacity-60">{t('The server needs Docker installed.')}</p>
            {system.data && !system.data.defaultRegistry && (
                <Alert kind="warning">{t('First choose a push registry below, so the new server can pull your apps.')}</Alert>
            )}
            <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); add.run() }}>
                <div className="grid gap-3 sm:grid-cols-2">
                    <Field label={t('IP address')}><Input required value={form.host} onChange={(e) => setForm({ ...form, host: e.target.value })} /></Field>
                    <Field label={t('Role')}>
                        <Select value={form.role} onChange={(e) => setForm({ ...form, role: e.target.value })}>
                            <option value="worker">{t('Worker')}</option>
                            <option value="manager">{t('Manager')}</option>
                        </Select>
                    </Field>
                    <Field label={t('SSH user')}><Input value={form.user} onChange={(e) => setForm({ ...form, user: e.target.value })} /></Field>
                    <Field label={t('SSH port')}><Input type="number" value={form.port} onChange={(e) => setForm({ ...form, port: Number(e.target.value) })} /></Field>
                </div>
                <div className="join w-full">
                    <Button icon="key" className="join-item flex-1" kind={ownKey ? 'secondary' : 'primary'} onClick={() => setOwnKey(false)}>{t('Public key')}</Button>
                    <Button icon="lock-key" className="join-item flex-1" kind={ownKey ? 'primary' : 'secondary'} onClick={() => setOwnKey(true)}>{t('Private key')}</Button>
                </div>
                {ownKey ? (
                    <Field label={t('SSH private key')} hint={t('Used once and not stored. It must not have a passphrase.')}>
                        <TextArea rows={5} value={form.privateKey} onChange={(e) => setForm({ ...form, privateKey: e.target.value })} />
                    </Field>
                ) : (
                    <div className="space-y-2">
                        <p className="text-sm">{t('Run this on the new server, as the SSH user above:')}</p>
                        <Terminal title="shell">{command}</Terminal>
                        <Button kind="secondary" icon={copied ? 'check' : 'copy'} disabled={!key.data}
                            onClick={() => navigator.clipboard.writeText(command).then(() => setCopied(true))}>
                            {copied ? t('Copied') : t('Copy command')}
                        </Button>
                        <p className="text-xs opacity-60">{t('This key stays with sraakdock. After the server has joined, you can delete the line from authorized_keys.')}</p>
                        {key.error && <Alert>{key.error.message}</Alert>}
                    </div>
                )}
                <Button type="submit" icon="plug" className="w-full" disabled={!ready || add.busy}>{t('Connect and add')}</Button>
                <Status action={add} />
            </form>
        </Modal>
    )
}

function Registries() {
    const { t } = useTranslation()
    const registries = useQuery({ queryKey: ['registries'], queryFn: () => api<Registry[]>('GET', '/registries') })
    const system = useQuery({ queryKey: ['system'], queryFn: () => api<System>('GET', '/system') })
    const [adding, setAdding] = useState(false)
    const remove = useAction((id: string) => api('DELETE', `/registries/${id}`))
    const choose = useAction((id: string) => api('PUT', '/registries/default', { id }))
    const enable = useAction(() => api('POST', '/registries/self'))
    const current = system.data?.defaultRegistry ?? ''
    const selfHosted = !!registries.data?.some((r) => r.selfHosted)
    const storage = useQuery({ queryKey: ['registry-storage'], queryFn: () => api<RegistryStorage>('GET', '/registries/self/storage'), enabled: selfHosted })
    const [editing, setEditing] = useState(false)
    return (
        <Card icon="package" title={t('Docker registries')} actions={<>
            {!selfHosted && <Button icon="database" kind="secondary" disabled={enable.busy} onClick={() => enable.run()}>{t('Enable self-hosted registry')}</Button>}
            <Button icon="plus" onClick={() => setAdding(true)}>{t('Add registry')}</Button>
        </>}>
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
            {selfHosted && storage.data && (
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-box border border-base-300 p-3">
                    <span className="flex items-center gap-2 text-sm">
                        <Icon name={storage.data.type === 's3' ? 'cloud' : 'hard-drive'} className="text-lg text-primary" />
                        {t('Self-hosted images are stored')} {storage.data.type === 's3'
                            ? <span className="font-mono">s3://{storage.data.bucket}{storage.data.folder && `/${storage.data.folder}`}</span>
                            : t('on this server\'s disk')}
                    </span>
                    <Button kind="secondary" icon="gear-six" onClick={() => setEditing(true)}>{t('Storage settings')}</Button>
                </div>
            )}
            {editing && storage.data && <StorageSettings saved={storage.data} onClose={() => setEditing(false)} />}
            {adding && <AddRegistry onClose={() => setAdding(false)} />}
        </Card>
    )
}

function StorageSettings({ saved, onClose }: { saved: RegistryStorage; onClose: () => void }) {
    const { t } = useTranslation()
    const [form, setForm] = useState<RegistryStorage>({ ...saved, secretKey: '' })
    const save = useAction(() => api('PUT', '/registries/self/storage', form), onClose)
    const set = (patch: Partial<RegistryStorage>) => setForm({ ...form, ...patch })
    const s3 = form.type === 's3'
    const changed = s3 || saved.type !== 'local'
    const ready = !s3 || (!!form.bucket && !!form.accessKey && (!!form.secretKey || saved.type === 's3'))
    return (
        <Modal icon="database" title={t('Registry storage')} onClose={onClose}>
            <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); save.run() }}>
                <div className="join w-full">
                    <Button icon="hard-drive" className="join-item flex-1" kind={s3 ? 'secondary' : 'primary'} onClick={() => set({ type: 'local' })}>{t('Local disk')}</Button>
                    <Button icon="cloud" className="join-item flex-1" kind={s3 ? 'primary' : 'secondary'} onClick={() => set({ type: 's3' })}>{t('S3')}</Button>
                </div>
                {s3 && (
                    <div className="grid gap-3 sm:grid-cols-2">
                        <Field label={t('Bucket')}><Input value={form.bucket} onChange={(e) => set({ bucket: e.target.value })} /></Field>
                        <Field label={t('Region')}><Input placeholder="us-east-1" value={form.region} onChange={(e) => set({ region: e.target.value })} /></Field>
                        <Field label={t('Access key')}><Input autoComplete="off" value={form.accessKey} onChange={(e) => set({ accessKey: e.target.value })} /></Field>
                        <Field label={t('Secret key')}>
                            <Input type="password" autoComplete="new-password" placeholder={saved.type === 's3' ? t('unchanged') : ''} value={form.secretKey ?? ''}
                                onChange={(e) => set({ secretKey: e.target.value })} />
                        </Field>
                        <div className="sm:col-span-2">
                            <Field label={t('Endpoint')} hint={t('Leave empty for Amazon S3. Set it for MinIO, Cloudflare R2 and other compatible services.')}>
                                <Input placeholder="https://s3.example.com" value={form.endpoint} onChange={(e) => set({ endpoint: e.target.value })} />
                            </Field>
                        </div>
                        <Field label={t('Folder in the bucket (optional)')}><Input value={form.folder} onChange={(e) => set({ folder: e.target.value })} /></Field>
                        <div className="self-end pb-1"><Check label={t('Path-style addresses')} checked={form.pathStyle} onChange={(pathStyle) => set({ pathStyle })} /></div>
                    </div>
                )}
                <p className="text-xs opacity-60">{t('Images your apps use are copied to the new storage, and builds wait meanwhile. This can take several minutes. If the copy fails, nothing changes.')}</p>
                <Button type="submit" icon="floppy-disk" className="w-full" disabled={!changed || !ready || save.busy}>{t('Save and copy images')}</Button>
                <Status action={save} />
            </form>
        </Modal>
    )
}

function AddRegistry({ onClose }: { onClose: () => void }) {
    const { t } = useTranslation()
    const [form, setForm] = useState({ domain: '', user: '', password: '', prefix: '' })
    const add = useAction(() => api('POST', '/registries', form), onClose)
    return (
        <Modal icon="package" title={t('Add registry')} onClose={onClose}>
            <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); add.run() }}>
                <Field label={t('Host')} hint={t('For example ghcr.io or docker.io')}>
                    <Input value={form.domain} onChange={(e) => setForm({ ...form, domain: e.target.value })} />
                </Field>
                <div className="grid gap-3 sm:grid-cols-2">
                    <Field label={t('User name')}><Input autoComplete="off" value={form.user} onChange={(e) => setForm({ ...form, user: e.target.value })} /></Field>
                    <Field label={t('Password')}><Input type="password" autoComplete="new-password" value={form.password} onChange={(e) => setForm({ ...form, password: e.target.value })} /></Field>
                </div>
                <Field label={t('Image prefix (optional)')}><Input value={form.prefix} onChange={(e) => setForm({ ...form, prefix: e.target.value })} /></Field>
                <Button type="submit" icon="plus" className="w-full" disabled={!form.domain || !form.user || !form.password || add.busy}>{t('Add registry')}</Button>
                <Status action={add} />
            </form>
        </Modal>
    )
}
